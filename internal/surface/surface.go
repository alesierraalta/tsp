// Package surface lists, for each Go function a change touches, every input and its origin,
// the sensitive sinks that input reaches, and whether a guard appears between them — with an
// empty verdict left for the reviewer or model.
//
// Like quality and arch, it is read-only and scoped to the change so pre-existing code does
// not drown the diff. It uses go/ast from the standard library only.
package surface

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/alesierraalta/tsp/internal/gitdiff"
)

// ErrUnusable marks a probe that measured no Go source file in the change.
var ErrUnusable = errors.New("surface probe unusable")

// Sink kinds named by the probe.
const (
	SinkFilesystemPath   = "filesystem-path"
	SinkExec             = "exec"
	SinkSQL              = "sql"
	SinkNetworkURL       = "network-url"
	SinkTemplateHTML     = "template-html"
	SinkDeserialization  = "deserialization"
	SinkRegex            = "regex"
	SinkArithmetic       = "arithmetic"
	SinkCaseLocale       = "case-locale"
	SinkTimezone         = "timezone"
	SinkBoundedLoopAlloc = "bounded-loop-alloc"
)

// Limitations named on every report so callers never mistake intra-procedural silence for safety.
const (
	noteInterprocedural = "cross-function taint, interface dispatch, reflection, and pointer/map/struct aliasing are not tracked (intra-procedural go/ast only)"
	noteGuardSemantics  = "guards are syntactic (prior validating/sanitizing calls or guarding if-checks); whether a guard is sufficient for the sink is left to the verdict"
)

// Row is one input-to-sink path inside a function touched by the change.
type Row struct {
	File     string `json:"file"`
	Line     int    `json:"line"`
	Function string `json:"function"`
	Input    string `json:"input"`
	Origin   string `json:"origin"`
	SinkKind string `json:"sink_kind"`
	Sink     string `json:"sink"`
	Guarded  bool   `json:"guarded"`
	Guard    string `json:"guard,omitempty"`
	Verdict  string `json:"verdict"`
}

// Report is what one surface probe measured.
type Report struct {
	Measured   []string `json:"measured,omitempty"`
	Skipped    []string `json:"skipped,omitempty"`
	NotChecked []string `json:"not_checked,omitempty"`
	Rows       []Row    `json:"rows,omitempty"`
}

// Unguarded returns the number of rows that have no guard between input and sink.
func (r Report) Unguarded() int {
	n := 0
	for _, row := range r.Rows {
		if !row.Guarded {
			n++
		}
	}
	return n
}

// Deps are the process boundaries, injected so the probe is testable without git.
type Deps struct {
	Git      gitdiff.Runner
	ReadFile func(string) ([]byte, error)
}

// Options configure one surface probe.
type Options struct {
	Cwd  string
	Base string // commit-ish to diff against; empty reads the working tree
	Deps Deps
}

// Run probes the Go functions touched by the change and returns the input/sink/guard inventory.
func Run(_ context.Context, opts Options) (Report, error) {
	d := withDefaults(opts.Deps)
	report := Report{
		NotChecked: []string{noteInterprocedural, noteGuardSemantics},
	}
	root, err := gitdiff.Root(opts.Cwd, d.Git)
	if err != nil {
		return report, fmt.Errorf("%w: not a git repository: nothing to probe", ErrUnusable)
	}
	ranges, err := gitdiff.ChangedRanges(root, opts.Base, d.Git)
	if err != nil {
		return report, fmt.Errorf("%w: %v", ErrUnusable, err)
	}
	if len(ranges) == 0 {
		return report, fmt.Errorf("%w: no changed files to probe", ErrUnusable)
	}
	goFiles, skipped := classifyFiles(ranges)
	report.Skipped = skipped
	if len(goFiles) == 0 {
		return report, fmt.Errorf("%w: no measurable Go source files in the change", ErrUnusable)
	}
	report.Measured = []string{"go"}
	for _, rel := range goFiles {
		src, err := d.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			continue
		}
		rows := analyzeGoFile(rel, src, ranges[rel])
		report.Rows = append(report.Rows, rows...)
	}
	sortRows(report.Rows)
	return report, nil
}

func withDefaults(d Deps) Deps {
	if d.Git == nil {
		d.Git = gitdiff.Default
	}
	if d.ReadFile == nil {
		d.ReadFile = os.ReadFile
	}
	return d
}

// classifyFiles splits changed paths into measurable Go source files (excluding _test.go)
// and unsupported non-Go file extensions recorded in Skipped.
func classifyFiles(ranges map[string][]gitdiff.Range) ([]string, []string) {
	var goFiles []string
	skippedSet := map[string]struct{}{}
	for rel := range ranges {
		ext := strings.ToLower(filepath.Ext(rel))
		if ext == ".go" {
			if strings.HasSuffix(rel, "_test.go") {
				continue
			}
			goFiles = append(goFiles, rel)
			continue
		}
		if ext != "" && !isDocOrConfigExt(ext) {
			skippedSet[strings.TrimPrefix(ext, ".")] = struct{}{}
		}
	}
	sort.Strings(goFiles)
	skipped := make([]string, 0, len(skippedSet))
	for k := range skippedSet {
		skipped = append(skipped, k)
	}
	sort.Strings(skipped)
	return goFiles, skipped
}

func isDocOrConfigExt(ext string) bool {
	switch ext {
	case ".md", ".txt", ".json", ".yaml", ".yml", ".toml", ".sum", ".mod", ".lock":
		return true
	}
	return false
}

// taintInfo records where a variable's value originated and its root input name.
type taintInfo struct {
	root   string
	origin string
}

// guardInfo records a guard observed for a variable (or its root) at a given AST position.
type guardInfo struct {
	pos  token.Pos
	desc string
}

func analyzeGoFile(rel string, src []byte, changed []gitdiff.Range) []Row {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, rel, src, 0)
	if err != nil {
		return nil
	}
	whole := gitdiff.WholeFile(changed)
	var rows []Row
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		startLine := fset.Position(fn.Pos()).Line
		endLine := fset.Position(fn.End()).Line
		if !whole && !overlapsAny(startLine, endLine, changed) {
			continue
		}
		rows = append(rows, analyzeFunc(fset, rel, fn)...)
	}
	return rows
}

func overlapsAny(start, end int, ranges []gitdiff.Range) bool {
	for _, r := range ranges {
		if r.First <= end && r.Last >= start {
			return true
		}
	}
	return false
}

func funcName(fn *ast.FuncDecl) string {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return fn.Name.Name
	}
	recv := exprTypeName(fn.Recv.List[0].Type)
	if recv == "" {
		return fn.Name.Name
	}
	return recv + "." + fn.Name.Name
}

func exprTypeName(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.Ident:
		return t.Name
	case *ast.StarExpr:
		return exprTypeName(t.X)
	case *ast.SelectorExpr:
		return exprTypeName(t.X) + "." + t.Sel.Name
	case *ast.IndexExpr:
		return exprTypeName(t.X)
	case *ast.IndexListExpr:
		return exprTypeName(t.X)
	}
	return ""
}

func analyzeFunc(fset *token.FileSet, rel string, fn *ast.FuncDecl) []Row {
	taint := map[string]taintInfo{}
	guards := map[string][]guardInfo{}
	respWriters := map[string]bool{}

	// Seed receiver.
	if fn.Recv != nil {
		for _, field := range fn.Recv.List {
			for _, name := range field.Names {
				if name.Name != "_" {
					taint[name.Name] = taintInfo{root: name.Name, origin: "receiver"}
				}
			}
		}
	}
	// Seed parameters.
	if fn.Type.Params != nil {
		for _, field := range fn.Type.Params.List {
			tname := exprTypeName(field.Type)
			origin := "param"
			if tname == "http.Request" {
				origin = "http"
			}
			for _, name := range field.Names {
				if name.Name == "_" {
					continue
				}
				if tname == "http.ResponseWriter" {
					respWriters[name.Name] = true
					continue
				}
				if tname == "context.Context" {
					continue
				}
				taint[name.Name] = taintInfo{root: name.Name, origin: origin}
			}
		}
	}

	var rows []Row
	seen := map[string]bool{}
	fname := funcName(fn)

	addRow := func(pos token.Pos, info taintInfo, kind, sink string, varNames []string) {
		line := fset.Position(pos).Line
		key := fmt.Sprintf("%s:%d:%s:%s:%s:%s", rel, line, fname, info.root, kind, sink)
		if seen[key] {
			return
		}
		seen[key] = true
		guardDesc := findGuard(guards, pos, info.root, varNames)
		rows = append(rows, Row{
			File:     rel,
			Line:     line,
			Function: fname,
			Input:    info.root,
			Origin:   info.origin,
			SinkKind: kind,
			Sink:     sink,
			Guarded:  guardDesc != "",
			Guard:    guardDesc,
			Verdict:  "",
		})
	}

	recordGuard := func(pos token.Pos, name, desc string) {
		guards[name] = append(guards[name], guardInfo{pos: pos, desc: desc})
		if ti, ok := taint[name]; ok && ti.root != name {
			guards[ti.root] = append(guards[ti.root], guardInfo{pos: pos, desc: desc})
		}
	}

	// Forward walk over statements in source order.
	var walkBlock func(stmts []ast.Stmt, inLoop bool)
	var walkStmt func(s ast.Stmt, inLoop bool)
	var inspectSinks func(n ast.Node, inLoop bool)

	inspectSinks = func(n ast.Node, inLoop bool) {
		if n == nil {
			return
		}
		ast.Inspect(n, func(node ast.Node) bool {
			switch x := node.(type) {
			case *ast.CallExpr:
				checkCallSink(x, taint, respWriters, addRow)
			case *ast.BinaryExpr:
				if inLoop && isArithOp(x.Op) {
					if ti, vars, ok := exprTaint(x, taint); ok {
						addRow(x.Pos(), ti, SinkArithmetic, x.Op.String(), vars)
					}
				} else if x.Op == token.QUO || x.Op == token.REM {
					// Division/modulo by tainted input is an arithmetic sink even outside loops.
					if ti, vars, ok := exprTaint(x.Y, taint); ok {
						addRow(x.Pos(), ti, SinkArithmetic, x.Op.String(), vars)
					}
				}
			}
			return true
		})
	}

	walkStmt = func(s ast.Stmt, inLoop bool) {
		if s == nil {
			return
		}
		switch st := s.(type) {
		case *ast.BlockStmt:
			walkBlock(st.List, inLoop)

		case *ast.AssignStmt:
			for _, rhs := range st.Rhs {
				inspectSinks(rhs, inLoop)
			}
			// Check arithmetic compound assignment (+=, -=, *=, /=).
			if isCompoundArith(st.Tok) {
				for _, rhs := range st.Rhs {
					if ti, vars, ok := exprTaint(rhs, taint); ok {
						addRow(st.Pos(), ti, SinkArithmetic, st.Tok.String(), vars)
					}
				}
			}
			// Propagate taint & sanitizer guards to LHS identifiers.
			for i, lhs := range st.Lhs {
				ident, ok := lhs.(*ast.Ident)
				if !ok || ident.Name == "_" {
					continue
				}
				var rhs ast.Expr
				if i < len(st.Rhs) {
					rhs = st.Rhs[i]
				} else if len(st.Rhs) == 1 {
					rhs = st.Rhs[0]
				}
				if rhs == nil {
					continue
				}
				if srcOrigin, ok := directInputOrigin(rhs); ok {
					taint[ident.Name] = taintInfo{root: ident.Name, origin: srcOrigin}
				} else if ti, vars, ok := exprTaint(rhs, taint); ok {
					taint[ident.Name] = ti
					if g := sanitizerGuard(rhs); g != "" {
						recordGuard(st.Pos(), ident.Name, g)
						for _, v := range vars {
							recordGuard(st.Pos(), v, g)
						}
					}
				}
			}

		case *ast.DeclStmt:
			gd, ok := st.Decl.(*ast.GenDecl)
			if !ok {
				return
			}
			for _, spec := range gd.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, val := range vs.Values {
					inspectSinks(val, inLoop)
					if i < len(vs.Names) && vs.Names[i].Name != "_" {
						name := vs.Names[i].Name
						if srcOrigin, ok := directInputOrigin(val); ok {
							taint[name] = taintInfo{root: name, origin: srcOrigin}
						} else if ti, vars, ok := exprTaint(val, taint); ok {
							taint[name] = ti
							if g := sanitizerGuard(val); g != "" {
								recordGuard(st.Pos(), name, g)
								for _, v := range vars {
									recordGuard(st.Pos(), v, g)
								}
							}
						}
					}
				}
			}

		case *ast.ExprStmt:
			inspectSinks(st.X, inLoop)

		case *ast.ReturnStmt:
			for _, r := range st.Results {
				inspectSinks(r, inLoop)
			}

		case *ast.GoStmt:
			inspectSinks(st.Call, inLoop)

		case *ast.DeferStmt:
			inspectSinks(st.Call, inLoop)

		case *ast.SendStmt:
			inspectSinks(st.Value, inLoop)

		case *ast.IfStmt:
			if st.Init != nil {
				walkStmt(st.Init, inLoop)
			}
			inspectSinks(st.Cond, inLoop)
			// If the condition tests a tainted variable (or a validation call/err from it),
			// record a guard for the post-if continuation (when body exits) or inside the guarded branch.
			condVars := referencedTainted(st.Cond, taint)
			if len(condVars) > 0 {
				desc := "if-check"
				if isContainmentCheck(st.Cond) {
					desc = "containment-check"
				}
				if blockExits(st.Body) {
					for _, v := range condVars {
						recordGuard(st.Body.End(), v, desc)
					}
				} else {
					for _, v := range condVars {
						recordGuard(st.Cond.End(), v, desc)
					}
				}
			} else if st.Init != nil && isErrCheck(st.Cond) && blockExits(st.Body) {
				// `if err := validate(x); err != nil { return err }` or `if v, err := parse(x); err != nil { return }`
				for _, v := range initValidatorTargets(st.Init, taint) {
					recordGuard(st.Body.End(), v, "validation-err-check")
				}
			}
			walkBlock(st.Body.List, inLoop)
			if st.Else != nil {
				walkStmt(st.Else, inLoop)
			}

		case *ast.SwitchStmt:
			if st.Init != nil {
				walkStmt(st.Init, inLoop)
			}
			if st.Tag != nil {
				inspectSinks(st.Tag, inLoop)
				for _, v := range referencedTainted(st.Tag, taint) {
					recordGuard(st.Tag.End(), v, "switch-allowlist")
				}
			}
			walkBlock(st.Body.List, inLoop)

		case *ast.CaseClause:
			walkBlock(st.Body, inLoop)

		case *ast.ForStmt:
			if st.Init != nil {
				walkStmt(st.Init, inLoop)
			}
			if st.Cond != nil {
				inspectSinks(st.Cond, inLoop)
				if ti, vars, ok := exprTaint(st.Cond, taint); ok {
					addRow(st.Cond.Pos(), ti, SinkBoundedLoopAlloc, "for-loop", vars)
					if as, ok := st.Init.(*ast.AssignStmt); ok {
						for _, lhs := range as.Lhs {
							if id, ok := lhs.(*ast.Ident); ok && id.Name != "_" {
								taint[id.Name] = ti
							}
						}
					}
				}
			}
			if st.Post != nil {
				walkStmt(st.Post, true)
			}
			walkBlock(st.Body.List, true)

		case *ast.RangeStmt:
			inspectSinks(st.X, inLoop)
			if ti, vars, ok := exprTaint(st.X, taint); ok {
				addRow(st.X.Pos(), ti, SinkBoundedLoopAlloc, "for-range", vars)
				if k, ok := st.Key.(*ast.Ident); ok && k.Name != "_" {
					taint[k.Name] = ti
				}
				if v, ok := st.Value.(*ast.Ident); ok && v.Name != "_" {
					taint[v.Name] = ti
				}
			}
			walkBlock(st.Body.List, true)
		}
	}

	walkBlock = func(stmts []ast.Stmt, inLoop bool) {
		for _, s := range stmts {
			walkStmt(s, inLoop)
		}
	}

	walkBlock(fn.Body.List, false)
	return rows
}

func findGuard(guards map[string][]guardInfo, sinkPos token.Pos, root string, varNames []string) string {
	candidates := append([]string{root}, varNames...)
	for _, name := range candidates {
		for _, g := range guards[name] {
			if g.pos <= sinkPos {
				return g.desc
			}
		}
	}
	return ""
}

func checkCallSink(
	call *ast.CallExpr,
	taint map[string]taintInfo,
	respWriters map[string]bool,
	addRow func(pos token.Pos, info taintInfo, kind, sink string, varNames []string),
) {
	// Builtin make([]T, n) / make(map[K]V, n) / make(chan T, n)
	if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "make" && len(call.Args) >= 2 {
		for _, arg := range call.Args[1:] {
			if ti, vars, ok := exprTaint(arg, taint); ok {
				addRow(call.Pos(), ti, SinkBoundedLoopAlloc, "make", vars)
			}
		}
		return
	}

	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return
	}
	pkg := exprTypeName(sel.X)
	method := sel.Sel.Name
	full := pkg + "." + method

	// 1. Filesystem path
	if isFilesystemSink(pkg, method) {
		if ti, vars, ok := argsTaint(call.Args, taint); ok {
			addRow(call.Pos(), ti, SinkFilesystemPath, full, vars)
		}
		return
	}

	// 2. Exec
	if isExecSink(pkg, method) {
		if ti, vars, ok := argsTaint(call.Args, taint); ok {
			addRow(call.Pos(), ti, SinkExec, full, vars)
		}
		return
	}

	// 3. SQL (only when query string itself is tainted, not bind params after a literal query)
	if isSQLSink(method) {
		qIdx := 0
		if strings.HasSuffix(method, "Context") {
			qIdx = 1
		}
		if qIdx < len(call.Args) {
			if ti, vars, ok := exprTaint(call.Args[qIdx], taint); ok {
				addRow(call.Pos(), ti, SinkSQL, full, vars)
			}
		}
		return
	}

	// 4. Network / URL
	if isNetworkSink(pkg, method) {
		if ti, vars, ok := argsTaint(call.Args, taint); ok {
			addRow(call.Pos(), ti, SinkNetworkURL, full, vars)
		}
		return
	}

	// 5. Template / HTML
	if isTemplateSink(pkg, method, call.Args, respWriters) {
		if ti, vars, ok := argsTaint(call.Args, taint); ok {
			addRow(call.Pos(), ti, SinkTemplateHTML, full, vars)
		}
		return
	}

	// 6. Deserialization
	if isDeserializationSink(pkg, method) {
		if ti, vars, ok := argsTaint(call.Args, taint); ok {
			addRow(call.Pos(), ti, SinkDeserialization, full, vars)
		}
		return
	}

	// 7. Regex construction
	if isRegexSink(pkg, method) {
		if len(call.Args) > 0 {
			if ti, vars, ok := exprTaint(call.Args[0], taint); ok {
				addRow(call.Pos(), ti, SinkRegex, full, vars)
			}
		}
		return
	}

	// 9. Case / locale
	if isCaseLocaleSink(pkg, method) {
		if ti, vars, ok := argsTaint(call.Args, taint); ok {
			addRow(call.Pos(), ti, SinkCaseLocale, full, vars)
		}
		return
	}

	// 10. Time zone
	if isTimezoneSink(pkg, method) {
		if ti, vars, ok := argsTaint(call.Args, taint); ok {
			addRow(call.Pos(), ti, SinkTimezone, full, vars)
		}
		return
	}
}

func isFilesystemSink(pkg, method string) bool {
	switch pkg {
	case "os":
		switch method {
		case "Open", "OpenFile", "ReadFile", "WriteFile", "Create", "Remove", "RemoveAll", "Mkdir", "MkdirAll", "Rename", "Stat", "Lstat", "DirFS":
			return true
		}
	case "ioutil":
		return method == "ReadFile" || method == "WriteFile"
	case "http":
		return method == "ServeFile"
	}
	return false
}

func isExecSink(pkg, method string) bool {
	switch pkg {
	case "exec":
		return method == "Command" || method == "CommandContext"
	case "os":
		return method == "StartProcess"
	case "syscall":
		return method == "Exec" || method == "ForkExec"
	}
	return false
}

func isSQLSink(method string) bool {
	switch method {
	case "Query", "QueryRow", "QueryContext", "QueryRowContext", "Exec", "ExecContext", "Prepare", "PrepareContext":
		return true
	}
	return false
}

func isNetworkSink(pkg, method string) bool {
	switch pkg {
	case "http":
		switch method {
		case "Get", "Post", "PostForm", "Head", "NewRequest", "NewRequestWithContext", "Redirect":
			return true
		}
	case "net":
		return method == "Dial" || method == "DialTimeout"
	case "url":
		return method == "Parse" || method == "ParseRequestURI"
	}
	return false
}

func isTemplateSink(pkg, method string, args []ast.Expr, respWriters map[string]bool) bool {
	if pkg == "template" {
		switch method {
		case "HTML", "JS", "CSS", "URL", "HTMLAttr", "JSStr":
			return true
		}
	}
	if respWriters[pkg] && method == "Write" {
		return true
	}
	if pkg == "fmt" && (method == "Fprintf" || method == "Fprint" || method == "Fprintln") && len(args) > 0 {
		if id, ok := args[0].(*ast.Ident); ok && respWriters[id.Name] {
			return true
		}
	}
	return false
}

func isDeserializationSink(pkg, method string) bool {
	switch pkg {
	case "json", "xml", "yaml", "toml":
		return method == "Unmarshal" || method == "NewDecoder"
	case "gob":
		return method == "NewDecoder"
	}
	return false
}

func isRegexSink(pkg, method string) bool {
	if pkg != "regexp" {
		return false
	}
	switch method {
	case "Compile", "MustCompile", "CompilePOSIX", "MustCompilePOSIX", "Match", "MatchString":
		return true
	}
	return false
}

func isCaseLocaleSink(pkg, method string) bool {
	switch pkg {
	case "strings":
		return method == "ToLower" || method == "ToUpper" || method == "EqualFold" || method == "Title"
	case "unicode":
		return method == "ToLower" || method == "ToUpper"
	case "cases":
		return method == "Lower" || method == "Upper" || method == "Title"
	}
	return false
}

func isTimezoneSink(pkg, method string) bool {
	if pkg == "time" {
		switch method {
		case "Parse", "ParseInLocation", "LoadLocation", "Date":
			return true
		}
	}
	return method == "In"
}

func isArithOp(op token.Token) bool {
	switch op {
	case token.ADD, token.SUB, token.MUL, token.QUO, token.REM:
		return true
	}
	return false
}

func isCompoundArith(tok token.Token) bool {
	switch tok {
	case token.ADD_ASSIGN, token.SUB_ASSIGN, token.MUL_ASSIGN, token.QUO_ASSIGN, token.REM_ASSIGN:
		return true
	}
	return false
}

func directInputOrigin(e ast.Expr) (string, bool) {
	var found string
	ast.Inspect(e, func(n ast.Node) bool {
		if found != "" {
			return false
		}
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		pkg := exprTypeName(sel.X)
		switch {
		case pkg == "os" && (sel.Sel.Name == "Getenv" || sel.Sel.Name == "LookupEnv"):
			found = "env"
		case pkg == "os" && sel.Sel.Name == "Args":
			found = "cli"
		case pkg == "flag":
			found = "cli"
		case pkg == "io" && sel.Sel.Name == "ReadAll":
			found = "io"
		case sel.Sel.Name == "FormValue" || sel.Sel.Name == "PathValue" || sel.Sel.Name == "Query" || sel.Sel.Name == "Cookie":
			found = "http"
		}
		return true
	})
	return found, found != ""
}

func exprTaint(e ast.Expr, taint map[string]taintInfo) (taintInfo, []string, bool) {
	var first taintInfo
	var vars []string
	seen := map[string]bool{}
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		if !ok {
			return true
		}
		if ti, ok := taint[id.Name]; ok {
			if !found {
				first = ti
				found = true
			}
			if !seen[id.Name] {
				seen[id.Name] = true
				vars = append(vars, id.Name)
			}
		}
		return true
	})
	return first, vars, found
}

func argsTaint(args []ast.Expr, taint map[string]taintInfo) (taintInfo, []string, bool) {
	for _, arg := range args {
		if ti, vars, ok := exprTaint(arg, taint); ok {
			return ti, vars, true
		}
	}
	return taintInfo{}, nil, false
}

func referencedTainted(e ast.Expr, taint map[string]taintInfo) []string {
	_, vars, _ := exprTaint(e, taint)
	return vars
}

func sanitizerGuard(e ast.Expr) string {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return ""
	}
	switch fn := call.Fun.(type) {
	case *ast.SelectorExpr:
		pkg := exprTypeName(fn.X)
		name := fn.Sel.Name
		full := pkg + "." + name
		switch full {
		case "html.EscapeString", "url.QueryEscape", "url.PathEscape", "regexp.QuoteMeta", "filepath.Base":
			return full
		}
		if isValidatorName(name) {
			return full
		}
	case *ast.Ident:
		if isValidatorName(fn.Name) {
			return fn.Name
		}
	}
	return ""
}

func isValidatorName(name string) bool {
	low := strings.ToLower(name)
	for _, prefix := range []string{"validate", "sanitize", "check", "allow", "clamp", "bound", "safe"} {
		if strings.HasPrefix(low, prefix) {
			return true
		}
	}
	return false
}

func isContainmentCheck(e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if sel.Sel.Name == "HasPrefix" || sel.Sel.Name == "Rel" || sel.Sel.Name == "Contains" {
			found = true
			return false
		}
		return true
	})
	return found
}

func isErrCheck(e ast.Expr) bool {
	bin, ok := e.(*ast.BinaryExpr)
	if !ok || bin.Op != token.NEQ {
		return false
	}
	l, lok := bin.X.(*ast.Ident)
	r, rok := bin.Y.(*ast.Ident)
	return (lok && l.Name == "err" && rok && r.Name == "nil") || (rok && r.Name == "err" && lok && l.Name == "nil")
}

func initValidatorTargets(init ast.Stmt, taint map[string]taintInfo) []string {
	as, ok := init.(*ast.AssignStmt)
	if !ok {
		return nil
	}
	var out []string
	for _, rhs := range as.Rhs {
		if sanitizerGuard(rhs) != "" {
			out = append(out, referencedTainted(rhs, taint)...)
		}
	}
	return out
}

func blockExits(b *ast.BlockStmt) bool {
	if b == nil || len(b.List) == 0 {
		return false
	}
	switch last := b.List[len(b.List)-1].(type) {
	case *ast.ReturnStmt, *ast.BranchStmt:
		return true
	case *ast.ExprStmt:
		if call, ok := last.X.(*ast.CallExpr); ok {
			if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "panic" {
				return true
			}
		}
	}
	return false
}

func sortRows(rows []Row) {
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].File != rows[j].File {
			return rows[i].File < rows[j].File
		}
		if rows[i].Line != rows[j].Line {
			return rows[i].Line < rows[j].Line
		}
		if rows[i].SinkKind != rows[j].SinkKind {
			return rows[i].SinkKind < rows[j].SinkKind
		}
		return rows[i].Input < rows[j].Input
	})
}
