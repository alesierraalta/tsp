// Package surface lists, for each function a change touches, every input and its origin,
// the sensitive sinks that input reaches, and whether a guard appears between them — with an
// empty verdict left for the reviewer or model.
//
// Like quality and arch, it is read-only and scoped to the change so pre-existing code does
// not drown the diff. Go functions are read with go/ast; JavaScript, TypeScript and Python are
// read by a tokenizer and an indentation scan, and their rows say so. Both are standard library only.
package surface

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/alesierraalta/tsp/internal/gitdiff"
)

// ErrUnusable marks a probe that measured no source file in the change.
var ErrUnusable = errors.New("surface probe unusable")

// FidelityHeuristic marks a row read by a tokenizer or an indentation scan rather than a parser.
const FidelityHeuristic = "heuristic"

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
	noteInterprocedural = "cross-function taint, interface dispatch, reflection, and pointer/map/struct aliasing are not tracked (intra-procedural)"
	noteGuardSemantics  = "guards are syntactic (prior validating/sanitizing calls or guarding if-checks); neither their polarity nor their strength is modelled, so a sink inside if (p.includes('..')) reads as guarded in every language, Go included, and whether a guard is sufficient for the sink is left to the verdict"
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
	Fidelity string `json:"fidelity,omitempty"`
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
	files, skipped := classifyFiles(ranges)
	report.Skipped = skipped
	changed := 0
	for _, lang := range measuredLanguages {
		changed += len(files[lang])
	}
	if changed == 0 {
		return report, fmt.Errorf("%w: no measurable Go, JavaScript/TypeScript or Python source files in the change", ErrUnusable)
	}
	analyzed := 0
	var unreadable []string
	// The note that names an unreadable file is also what the exit-2 message repeats, so a change whose
	// every file is unreadable still says which files those are.
	notMeasured := func(note string) {
		report.NotChecked = append(report.NotChecked, note)
		unreadable = append(unreadable, note)
	}
	for _, lang := range measuredLanguages {
		measured := false
		for _, rel := range files[lang] {
			src, err := d.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
			if err != nil {
				notMeasured(fmt.Sprintf("%s: could not be read (%v); not measured", rel, err))
				continue
			}
			rows, problem := analyzeSource(lang, rel, src, ranges[rel])
			if problem != "" {
				notMeasured(fmt.Sprintf("%s: could not be read (%s); not measured", rel, problem))
				continue
			}
			analyzed++
			measured = true
			report.Rows = append(report.Rows, rows...)
		}
		if measured {
			report.Measured = append(report.Measured, lang)
		}
	}
	if analyzed == 0 {
		return report, fmt.Errorf("%w: could not read or analyze any changed source file: %s", ErrUnusable, strings.Join(unreadable, "; "))
	}
	report.NotChecked = append(report.NotChecked, fidelityNotes(report.Measured)...)
	sortRows(report.Rows)
	return report, nil
}

// measuredLanguages fixes the order languages are measured in, so a report reads the same every run.
var measuredLanguages = []string{"go", "javascript", "typescript", "python"}

// analyzeSource reads one file with the extractor its language needs; a non-empty problem names why
// the file could not be read.
func analyzeSource(lang, rel string, src []byte, changed []gitdiff.Range) ([]Row, string) {
	switch lang {
	case "go":
		return analyzeGoFile(rel, src, changed)
	case "javascript", "typescript":
		return analyzeJSFile(rel, src, changed)
	case "python":
		return analyzePyFile(rel, src, changed)
	}
	return nil, "no extractor reads this language"
}

// fidelityNotes names what each measured heuristic extractor cannot see.
func fidelityNotes(measured []string) []string {
	var notes []string
	jsNoted := false
	for _, lang := range measured {
		switch lang {
		case "javascript", "typescript":
			if !jsNoted {
				notes = append(notes, noteJSTokenizer)
				jsNoted = true
			}
		case "python":
			notes = append(notes, notePythonIndentation)
		}
	}
	return notes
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

// classifyFiles groups changed paths by the extractor that can read them, and records the file
// extensions no extractor reads in Skipped. A test file is neither: it is excluded from the probe, so
// a change that touches only tests exits 2 without calling a test extension unsupported.
func classifyFiles(ranges map[string][]gitdiff.Range) (map[string][]string, []string) {
	files := map[string][]string{}
	skippedSet := map[string]struct{}{}
	for rel := range ranges {
		ext := strings.ToLower(filepath.Ext(rel))
		if isTestSource(rel) {
			continue
		}
		if lang, ok := languageOf(ext); ok {
			files[lang] = append(files[lang], rel)
			continue
		}
		if ext != "" && !isDocOrConfigExt(ext) {
			skippedSet[strings.TrimPrefix(ext, ".")] = struct{}{}
		}
	}
	for _, list := range files {
		sort.Strings(list)
	}
	skipped := make([]string, 0, len(skippedSet))
	for k := range skippedSet {
		skipped = append(skipped, k)
	}
	sort.Strings(skipped)
	return files, skipped
}

// languageOf names the measured language of a file extension.
func languageOf(ext string) (string, bool) {
	switch ext {
	case ".go":
		return "go", true
	case ".js", ".jsx", ".mjs", ".cjs":
		return "javascript", true
	case ".ts", ".tsx":
		return "typescript", true
	case ".py":
		return "python", true
	}
	return "", false
}

// testDirs is the directory vocabulary the gate skips, copied from internal/gate/gate.go's
// excludedDirs (gate.go:30): test, fixture, dependency and build trees. A JS/TS/Python file under one
// is not production source, so the probe does not measure it.
var testDirs = map[string]bool{
	"test": true, "tests": true, "spec": true, "__tests__": true, "e2e": true,
	"fixture": true, "fixtures": true, "eval": true, "evals": true,
	"node_modules": true, "vendor": true, "dist": true, "build": true, "target": true,
	".venv": true, "venv": true, ".cache": true, ".claude": true,
	"site-packages": true, "dist-packages": true, "__pypackages__": true,
}

// isTestSource reports whether a changed source file is excluded from the probe. Go keeps the contract
// it has always had — only *_test.go — while JavaScript, TypeScript and Python follow the gate's
// non-production rule: *.test.*, *.spec.*, *.d.ts, test_*.py and *_test.py anywhere, plus anything
// under a directory testDirs names. This is a copy of internal/gate/gate.go (excludedDirs at :30,
// IsProductionSource at :133) because a probe may not import the gate — .tsp-arch.json forbids the
// edge — so the two lists must stay in sync; TestTestSourceVocabularyMatchesTheGate pins them.
func isTestSource(rel string) bool {
	lower := filepath.ToSlash(strings.ToLower(rel))
	segments := strings.Split(lower, "/")
	base := segments[len(segments)-1]
	switch filepath.Ext(lower) {
	case ".go":
		return strings.HasSuffix(base, "_test.go")
	case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".py":
	default:
		return false
	}
	if strings.HasSuffix(lower, ".d.ts") || strings.Contains(lower, ".test.") || strings.Contains(lower, ".spec.") {
		return true
	}
	if strings.HasSuffix(base, "_test.py") || (strings.HasPrefix(base, "test_") && strings.HasSuffix(base, ".py")) {
		return true
	}
	for _, dir := range segments[:len(segments)-1] {
		if testDirs[dir] {
			return true
		}
	}
	return false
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

// taintedRef is one concrete variable (or inline direct source) reaching a sink.
type taintedRef struct {
	varName string // empty for inline direct sources (never guarded)
	info    taintInfo
}

// guardInfo records a guard active for a specific variable over [start, end] (end==0 means rest of func).
type guardInfo struct {
	start token.Pos
	end   token.Pos
	desc  string
}

func analyzeGoFile(rel string, src []byte, changed []gitdiff.Range) ([]Row, string) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, rel, src, 0)
	if err != nil {
		return nil, goSyntaxReason(err)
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
	return rows, ""
}

// goSyntaxReason keeps the first syntax error, without the position the file is already named by, so
// one note stays one line.
func goSyntaxReason(err error) string {
	var list scanner.ErrorList
	if errors.As(err, &list) && len(list) > 0 {
		return list[0].Msg
	}
	return "invalid syntax"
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
		if left := exprTypeName(t.X); left != "" {
			return left + "." + t.Sel.Name
		}
		return t.Sel.Name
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
	errValidators := map[string][]string{}
	respWriters := map[string]bool{}

	if fn.Recv != nil {
		for _, field := range fn.Recv.List {
			for _, name := range field.Names {
				if name.Name != "_" {
					taint[name.Name] = taintInfo{root: name.Name, origin: "receiver"}
				}
			}
		}
	}
	seedParams(fn.Type.Params, taint, respWriters)

	var rows []Row
	seen := map[string]bool{}
	fname := funcName(fn)

	addRefRow := func(pos token.Pos, ref taintedRef, kind, sink string) {
		line := fset.Position(pos).Line
		guardDesc := ""
		if ref.varName != "" {
			guardDesc = findGuard(guards, pos, ref.varName)
		}
		key := fmt.Sprintf("%s:%d:%s:%s:%s:%s:%s:%t", rel, line, fname, ref.varName, ref.info.root, kind, sink, guardDesc != "")
		if seen[key] {
			return
		}
		seen[key] = true
		rows = append(rows, Row{
			File:     rel,
			Line:     line,
			Function: fname,
			Input:    ref.info.root,
			Origin:   ref.info.origin,
			SinkKind: kind,
			Sink:     sink,
			Guarded:  guardDesc != "",
			Guard:    guardDesc,
			Verdict:  "",
		})
	}

	addRows := func(pos token.Pos, refs []taintedRef, kind, sink string) {
		for _, ref := range refs {
			addRefRow(pos, ref, kind, sink)
		}
	}

	recordGuard := func(start, end token.Pos, name, desc string) {
		if name == "" {
			return
		}
		guards[name] = append(guards[name], guardInfo{start: start, end: end, desc: desc})
	}

	var walkBlock func(stmts []ast.Stmt, inLoop bool)
	var walkStmt func(s ast.Stmt, inLoop bool)
	var inspectSinks func(n ast.Node, inLoop bool)

	inspectSinks = func(n ast.Node, inLoop bool) {
		if n == nil {
			return
		}
		ast.Inspect(n, func(node ast.Node) bool {
			switch x := node.(type) {
			case *ast.FuncLit:
				// Analyze closure body with outer taint/guards plus its own parameters.
				if x.Type != nil {
					seedParams(x.Type.Params, taint, respWriters)
				}
				if x.Body != nil {
					walkBlock(x.Body.List, inLoop)
				}
				return false
			case *ast.CallExpr:
				checkCallSink(x, taint, respWriters, addRows)
			case *ast.BinaryExpr:
				if inLoop && isArithOp(x.Op) {
					if refs := exprTaints(x, taint); len(refs) > 0 {
						addRows(x.Pos(), refs, SinkArithmetic, x.Op.String())
					}
				} else if x.Op == token.QUO || x.Op == token.REM {
					if refs := exprTaints(x.Y, taint); len(refs) > 0 {
						addRows(x.Pos(), refs, SinkArithmetic, x.Op.String())
					}
				}
			}
			return true
		})
	}

	assignValue := func(pos token.Pos, name string, rhs ast.Expr, hasErrSibling bool) {
		if name == "_" {
			return
		}
		// Never taint an error variable; instead remember which tainted vars a validator checked.
		if name == "err" || strings.HasSuffix(name, "Err") {
			delete(taint, name)
			delete(guards, name)
			if sanitizerGuard(rhs) != "" {
				errValidators[name] = referencedVarNames(rhs, taint)
			} else {
				delete(errValidators, name)
			}
			return
		}
		// Reassignment invalidates any earlier guard on this variable.
		delete(guards, name)
		if srcOrigin, _, ok := directInputOrigin(rhs); ok {
			taint[name] = taintInfo{root: name, origin: srcOrigin}
			return
		}
		refs := exprTaints(rhs, taint)
		if len(refs) == 0 {
			delete(taint, name)
			return
		}
		taint[name] = refs[0].info
		if g := sanitizerGuard(rhs); g != "" && !hasErrSibling {
			// Single-return sanitizer (e.g. html.EscapeString) guards only the new variable, not its source.
			recordGuard(pos, 0, name, g)
			return
		}
		// If every tainted input feeding this expression is already guarded at pos, carry that guard forward.
		if g := allRefsGuarded(guards, pos, refs); g != "" {
			recordGuard(pos, 0, name, g)
		}
	}

	walkStmt = func(s ast.Stmt, inLoop bool) {
		if s == nil {
			return
		}
		switch st := s.(type) {
		case *ast.BlockStmt:
			walkBlock(st.List, inLoop)

		case *ast.LabeledStmt:
			walkStmt(st.Stmt, inLoop)

		case *ast.AssignStmt:
			for _, rhs := range st.Rhs {
				inspectSinks(rhs, inLoop)
			}
			if isCompoundArith(st.Tok) {
				for _, rhs := range st.Rhs {
					if refs := exprTaints(rhs, taint); len(refs) > 0 {
						addRows(st.Pos(), refs, SinkArithmetic, st.Tok.String())
					}
				}
			}
			hasErr := lhsHasErr(st.Lhs)
			for i, lhs := range st.Lhs {
				ident, ok := lhs.(*ast.Ident)
				if !ok {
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
				assignValue(st.Pos(), ident.Name, rhs, hasErr)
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
					if i < len(vs.Names) {
						assignValue(st.Pos(), vs.Names[i].Name, val, false)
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
			condVars := referencedVarNames(st.Cond, taint)
			bodyExits := blockExits(st.Body)
			elseExits := stmtExits(st.Else)
			if len(condVars) > 0 {
				desc := "if-check"
				if isContainmentCheck(st.Cond) {
					desc = "containment-check"
				}
				if bodyExits {
					for _, v := range condVars {
						recordGuard(st.Body.End(), 0, v, desc)
					}
				} else {
					// Non-exiting if: guard applies ONLY inside the then-body, never in else or after the if.
					for _, v := range condVars {
						recordGuard(st.Body.Pos(), st.Body.End(), v, desc)
					}
					if elseExits {
						for _, v := range condVars {
							recordGuard(st.End(), 0, v, desc)
						}
					}
				}
			} else if errVar, ok := checkedErrVar(st.Cond); ok && bodyExits {
				for _, v := range errValidators[errVar] {
					recordGuard(st.Body.End(), 0, v, "validation-err-check")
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
				tagVars := referencedVarNames(st.Tag, taint)
				end := st.Body.End()
				if switchDefaultExits(st.Body) {
					end = 0
				}
				for _, v := range tagVars {
					recordGuard(st.Body.Pos(), end, v, "switch-allowlist")
				}
			}
			walkBlock(st.Body.List, inLoop)

		case *ast.TypeSwitchStmt:
			if st.Init != nil {
				walkStmt(st.Init, inLoop)
			}
			walkStmt(st.Assign, inLoop)
			walkBlock(st.Body.List, inLoop)

		case *ast.SelectStmt:
			walkBlock(st.Body.List, inLoop)

		case *ast.CommClause:
			if st.Comm != nil {
				walkStmt(st.Comm, inLoop)
			}
			walkBlock(st.Body, inLoop)

		case *ast.CaseClause:
			walkBlock(st.Body, inLoop)

		case *ast.ForStmt:
			if st.Init != nil {
				walkStmt(st.Init, inLoop)
			}
			if st.Cond != nil {
				inspectSinks(st.Cond, inLoop)
				if refs := exprTaints(st.Cond, taint); len(refs) > 0 {
					addRows(st.Cond.Pos(), refs, SinkBoundedLoopAlloc, "for-loop")
					if as, ok := st.Init.(*ast.AssignStmt); ok {
						for _, lhs := range as.Lhs {
							if id, ok := lhs.(*ast.Ident); ok && id.Name != "_" {
								taint[id.Name] = refs[0].info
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
			if refs := exprTaints(st.X, taint); len(refs) > 0 {
				addRows(st.X.Pos(), refs, SinkBoundedLoopAlloc, "for-range")
				if k, ok := st.Key.(*ast.Ident); ok && k.Name != "_" {
					taint[k.Name] = refs[0].info
				}
				if v, ok := st.Value.(*ast.Ident); ok && v.Name != "_" {
					taint[v.Name] = refs[0].info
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

func seedParams(params *ast.FieldList, taint map[string]taintInfo, respWriters map[string]bool) {
	if params == nil {
		return
	}
	for _, field := range params.List {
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

func lhsHasErr(lhs []ast.Expr) bool {
	for _, e := range lhs {
		if id, ok := e.(*ast.Ident); ok && (id.Name == "err" || strings.HasSuffix(id.Name, "Err")) {
			return true
		}
	}
	return false
}

func findGuard(guards map[string][]guardInfo, sinkPos token.Pos, varName string) string {
	for _, g := range guards[varName] {
		if g.start <= sinkPos && (g.end == 0 || sinkPos <= g.end) {
			return g.desc
		}
	}
	return ""
}

func allRefsGuarded(guards map[string][]guardInfo, pos token.Pos, refs []taintedRef) string {
	if len(refs) == 0 {
		return ""
	}
	first := ""
	for _, ref := range refs {
		if ref.varName == "" {
			return ""
		}
		g := findGuard(guards, pos, ref.varName)
		if g == "" {
			return ""
		}
		if first == "" {
			first = g
		}
	}
	return first
}

func checkCallSink(
	call *ast.CallExpr,
	taint map[string]taintInfo,
	respWriters map[string]bool,
	addRows func(pos token.Pos, refs []taintedRef, kind, sink string),
) {
	if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "make" && len(call.Args) >= 2 {
		if refs := argsTaints(call.Args[1:], taint); len(refs) > 0 {
			addRows(call.Pos(), refs, SinkBoundedLoopAlloc, "make")
		}
		return
	}

	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return
	}
	pkg := exprTypeName(sel.X)
	method := sel.Sel.Name
	full := method
	if pkg != "" {
		full = pkg + "." + method
	}

	if isFilesystemSink(pkg, method) {
		if refs := argsTaints(call.Args, taint); len(refs) > 0 {
			addRows(call.Pos(), refs, SinkFilesystemPath, full)
		}
		return
	}

	if isExecSink(pkg, method) {
		if refs := argsTaints(call.Args, taint); len(refs) > 0 {
			addRows(call.Pos(), refs, SinkExec, full)
		}
		return
	}

	if isSQLSink(method) {
		qIdx := 0
		if strings.HasSuffix(method, "Context") {
			qIdx = 1
		}
		if qIdx < len(call.Args) {
			if refs := exprTaints(call.Args[qIdx], taint); len(refs) > 0 {
				addRows(call.Pos(), refs, SinkSQL, full)
			}
		}
		return
	}

	if isNetworkSink(pkg, method) {
		if refs := argsTaints(call.Args, taint); len(refs) > 0 {
			addRows(call.Pos(), refs, SinkNetworkURL, full)
		}
		return
	}

	if isTemplateSink(pkg, method, call.Args, respWriters) {
		if refs := argsTaints(call.Args, taint); len(refs) > 0 {
			addRows(call.Pos(), refs, SinkTemplateHTML, full)
		}
		return
	}

	if isDeserializationSink(pkg, method) {
		if refs := argsTaints(call.Args, taint); len(refs) > 0 {
			addRows(call.Pos(), refs, SinkDeserialization, full)
		}
		return
	}

	if isRegexSink(pkg, method) {
		if len(call.Args) > 0 {
			if refs := exprTaints(call.Args[0], taint); len(refs) > 0 {
				addRows(call.Pos(), refs, SinkRegex, full)
			}
		}
		return
	}

	if isCaseLocaleSink(pkg, method) {
		if refs := argsTaints(call.Args, taint); len(refs) > 0 {
			addRows(call.Pos(), refs, SinkCaseLocale, full)
		}
		return
	}

	if isTimezoneSink(pkg, method) {
		if refs := argsTaints(call.Args, taint); len(refs) > 0 {
			addRows(call.Pos(), refs, SinkTimezone, full)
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

func directInputOrigin(e ast.Expr) (string, string, bool) {
	var origin, label string
	ast.Inspect(e, func(n ast.Node) bool {
		if origin != "" {
			return false
		}
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		pkg := exprTypeName(sel.X)
		switch {
		case pkg == "os" && (sel.Sel.Name == "Getenv" || sel.Sel.Name == "LookupEnv"):
			origin, label = "env", pkg+"."+sel.Sel.Name
		case pkg == "os" && sel.Sel.Name == "Args":
			origin, label = "cli", "os.Args"
		case pkg == "flag":
			origin, label = "cli", "flag."+sel.Sel.Name
		case pkg == "io" && sel.Sel.Name == "ReadAll":
			origin, label = "io", "io.ReadAll"
		case sel.Sel.Name == "FormValue" || sel.Sel.Name == "PathValue" || sel.Sel.Name == "Query" || sel.Sel.Name == "Cookie":
			origin, label = "http", sel.Sel.Name
		}
		return true
	})
	return origin, label, origin != ""
}

// exprTaints returns every distinct tainted variable or inline direct input source referenced by e.
func exprTaints(e ast.Expr, taint map[string]taintInfo) []taintedRef {
	var refs []taintedRef
	seenVars := map[string]bool{}
	seenDirect := map[string]bool{}
	ast.Inspect(e, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.SelectorExpr:
			pkg := exprTypeName(x.X)
			var origin, label string
			switch {
			case pkg == "os" && (x.Sel.Name == "Getenv" || x.Sel.Name == "LookupEnv"):
				origin, label = "env", pkg+"."+x.Sel.Name
			case pkg == "os" && x.Sel.Name == "Args":
				origin, label = "cli", "os.Args"
			case pkg == "flag":
				origin, label = "cli", "flag."+x.Sel.Name
			case pkg == "io" && x.Sel.Name == "ReadAll":
				origin, label = "io", "io.ReadAll"
			case x.Sel.Name == "FormValue" || x.Sel.Name == "PathValue" || x.Sel.Name == "Query" || x.Sel.Name == "Cookie":
				origin, label = "http", x.Sel.Name
			}
			if origin != "" {
				key := origin + ":" + label
				if !seenDirect[key] {
					seenDirect[key] = true
					refs = append(refs, taintedRef{varName: "", info: taintInfo{root: label, origin: origin}})
				}
				return false
			}
		case *ast.Ident:
			if ti, ok := taint[x.Name]; ok && !seenVars[x.Name] {
				seenVars[x.Name] = true
				refs = append(refs, taintedRef{varName: x.Name, info: ti})
			}
		}
		return true
	})
	return refs
}

func argsTaints(args []ast.Expr, taint map[string]taintInfo) []taintedRef {
	var all []taintedRef
	seen := map[string]bool{}
	for _, arg := range args {
		for _, ref := range exprTaints(arg, taint) {
			key := ref.varName + ":" + ref.info.root + ":" + ref.info.origin
			if !seen[key] {
				seen[key] = true
				all = append(all, ref)
			}
		}
	}
	return all
}

func referencedVarNames(e ast.Expr, taint map[string]taintInfo) []string {
	var out []string
	for _, ref := range exprTaints(e, taint) {
		if ref.varName != "" {
			out = append(out, ref.varName)
		}
	}
	return out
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
		full := name
		if pkg != "" {
			full = pkg + "." + name
		}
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

func checkedErrVar(e ast.Expr) (string, bool) {
	bin, ok := e.(*ast.BinaryExpr)
	if !ok || bin.Op != token.NEQ {
		return "", false
	}
	l, lok := bin.X.(*ast.Ident)
	r, rok := bin.Y.(*ast.Ident)
	if lok && rok && r.Name == "nil" && (l.Name == "err" || strings.HasSuffix(l.Name, "Err")) {
		return l.Name, true
	}
	if lok && rok && l.Name == "nil" && (r.Name == "err" || strings.HasSuffix(r.Name, "Err")) {
		return r.Name, true
	}
	return "", false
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

func stmtExits(s ast.Stmt) bool {
	if s == nil {
		return false
	}
	if b, ok := s.(*ast.BlockStmt); ok {
		return blockExits(b)
	}
	return false
}

func switchDefaultExits(body *ast.BlockStmt) bool {
	if body == nil {
		return false
	}
	for _, s := range body.List {
		cc, ok := s.(*ast.CaseClause)
		if ok && cc.List == nil {
			return blockExits(&ast.BlockStmt{List: cc.Body})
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
