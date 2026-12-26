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
