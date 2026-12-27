package surface

import (
	"fmt"
	"go/ast"
	"go/token"
	"maps"
	"slices"
	"strings"
)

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

// goFuncScan is what the walk of one Go function knows so far.
type goFuncScan struct {
	fset     *token.FileSet
	file     string // path reported in every row
	function string // name reported in every row
	usesTime bool   // the file imports time, so x.In(y) may set a time zone

	taint         map[string]taintInfo   // variables that currently carry an input
	guards        map[string][]guardInfo // where each variable is guarded
	errValidators map[string][]string    // error variable -> inputs its validator checked
	respWriters   map[string]bool        // names that are an http.ResponseWriter

	rows []Row
	seen map[string]bool // rows already reported
}

func analyzeFunc(fset *token.FileSet, rel string, fn *ast.FuncDecl, usesTime bool) []Row {
	s := newGoFuncScan(fset, rel, fn)
	s.usesTime = usesTime
	s.walkBlock(fn.Body.List, false)
	return s.rows
}

// newGoFuncScan starts a scan with the receiver and parameters as the known inputs.
func newGoFuncScan(fset *token.FileSet, rel string, fn *ast.FuncDecl) *goFuncScan {
	s := &goFuncScan{
		fset:          fset,
		file:          rel,
		taint:         map[string]taintInfo{},
		guards:        map[string][]guardInfo{},
		errValidators: map[string][]string{},
		respWriters:   map[string]bool{},
		seen:          map[string]bool{},
	}
	if fn.Recv != nil {
		for _, field := range fn.Recv.List {
			for _, name := range field.Names {
				if name.Name != "_" {
					s.taint[name.Name] = taintInfo{root: name.Name, origin: "receiver"}
				}
			}
		}
	}
	seedParams(fn.Type.Params, s.taint, s.respWriters)
	s.function = funcName(fn)
	return s
}

// addRow reports one input reaching one sink, once.
func (s *goFuncScan) addRow(pos token.Pos, ref taintedRef, kind, sink string) {
	line := s.fset.Position(pos).Line
	guardDesc := ""
	if ref.varName != "" {
		guardDesc = findGuard(s.guards, pos, ref.varName)
	}
	key := fmt.Sprintf("%s:%d:%s:%s:%s:%s:%s:%t", s.file, line, s.function, ref.varName, ref.info.root, kind, sink, guardDesc != "")
	if s.seen[key] {
		return
	}
	s.seen[key] = true
	s.rows = append(s.rows, Row{
		File:     s.file,
		Line:     line,
		Function: s.function,
		Input:    ref.info.root,
		Origin:   ref.info.origin,
		SinkKind: kind,
		Sink:     sink,
		Guarded:  guardDesc != "",
		Guard:    guardDesc,
		Verdict:  "",
	})
}

func (s *goFuncScan) addRows(pos token.Pos, refs []taintedRef, kind, sink string) {
	for _, ref := range refs {
		s.addRow(pos, ref, kind, sink)
	}
}

func (s *goFuncScan) recordGuard(start, end token.Pos, name, desc string) {
	if name == "" {
		return
	}
	s.guards[name] = append(s.guards[name], guardInfo{start: start, end: end, desc: desc})
}

func (s *goFuncScan) recordGuards(start, end token.Pos, names []string, desc string) {
	for _, name := range names {
		s.recordGuard(start, end, name, desc)
	}
}

// inspectSinks reports every sink inside an expression, closure bodies included.
func (s *goFuncScan) inspectSinks(n ast.Node, inLoop bool) {
	if n == nil {
		return
	}
	ast.Inspect(n, func(node ast.Node) bool {
		switch x := node.(type) {
		case *ast.FuncLit:
			s.walkClosure(x, inLoop)
			return false
		case *ast.CallExpr:
			s.checkCallSink(x)
		case *ast.BinaryExpr:
			s.checkArithmeticSink(x, inLoop)
		}
		return true
	})
}

// walkClosure analyzes a closure body with outer taint and guards plus its own parameters.
func (s *goFuncScan) walkClosure(lit *ast.FuncLit, inLoop bool) {
	if lit.Type != nil {
		defer s.hideOuter(lit.Type.Params)()
		seedParams(lit.Type.Params, s.taint, s.respWriters)
	}
	if lit.Body != nil {
		s.walkBlock(lit.Body.List, inLoop)
	}
}

// hideOuter forgets the outer variables that parameters shadow, and returns what brings them back.
func (s *goFuncScan) hideOuter(params *ast.FieldList) func() {
	taint, guards, respWriters := maps.Clone(s.taint), maps.Clone(s.guards), maps.Clone(s.respWriters)
	var names []string
	if params != nil {
		for _, field := range params.List {
			for _, name := range field.Names {
				names = append(names, name.Name)
				delete(s.taint, name.Name)
				delete(s.guards, name.Name)
				delete(s.respWriters, name.Name)
			}
		}
	}
	return func() {
		for _, name := range names {
			restore(s.taint, taint, name)
			restore(s.guards, guards, name)
			restore(s.respWriters, respWriters, name)
		}
	}
}

func restore[V any](into, from map[string]V, name string) {
	if v, ok := from[name]; ok {
		into[name] = v
	} else {
		delete(into, name)
	}
}

// checkArithmeticSink counts any arithmetic on an input inside a loop, else only an input divisor.
func (s *goFuncScan) checkArithmeticSink(x *ast.BinaryExpr, inLoop bool) {
	if inLoop && isArithOp(x.Op) {
		if refs := exprTaints(x, s.taint); len(refs) > 0 {
			s.addRows(x.Pos(), refs, SinkArithmetic, x.Op.String())
		}
	} else if x.Op == token.QUO || x.Op == token.REM {
		if refs := exprTaints(x.Y, s.taint); len(refs) > 0 {
			s.addRows(x.Pos(), refs, SinkArithmetic, x.Op.String())
		}
	}
}

// assignValue updates what name carries and how it is guarded after `name = rhs`.
func (s *goFuncScan) assignValue(pos token.Pos, name string, rhs ast.Expr, hasErrSibling bool) {
	if name == "_" {
		return
	}
	// Never taint an error variable; instead remember which tainted vars a validator checked.
	if isErrName(name) {
		s.assignErrorVar(name, rhs)
		return
	}
	// Reassignment invalidates any earlier guard on this variable.
	delete(s.guards, name)
	if srcOrigin, ok := directInputOrigin(rhs); ok {
		s.taint[name] = taintInfo{root: name, origin: srcOrigin}
		return
	}
	refs := exprTaints(rhs, s.taint)
	if len(refs) == 0 {
		delete(s.taint, name)
		return
	}
	s.taint[name] = refs[0].info
	if g := sanitizerGuard(rhs); g != "" && !hasErrSibling {
		// Single-return sanitizer (e.g. html.EscapeString) guards only the new variable, not its source.
		s.recordGuard(pos, 0, name, g)
		return
	}
	// If every tainted input feeding this expression is already guarded at pos, carry that guard forward.
	if g := allRefsGuarded(s.guards, pos, refs); g != "" {
		s.recordGuard(pos, 0, name, g)
	}
}

func (s *goFuncScan) assignErrorVar(name string, rhs ast.Expr) {
	delete(s.taint, name)
	delete(s.guards, name)
	if sanitizerGuard(rhs) != "" {
		s.errValidators[name] = referencedVarNames(rhs, s.taint)
	} else {
		delete(s.errValidators, name)
	}
}

func (s *goFuncScan) walkBlock(stmts []ast.Stmt, inLoop bool) {
	for _, stmt := range stmts {
		s.walkStmt(stmt, inLoop)
	}
}

func (s *goFuncScan) walkStmt(stmt ast.Stmt, inLoop bool) {
	if stmt == nil {
		return
	}
	switch st := stmt.(type) {
	case *ast.BlockStmt:
		s.walkBlock(st.List, inLoop)
	case *ast.LabeledStmt:
		s.walkStmt(st.Stmt, inLoop)
	case *ast.AssignStmt:
		s.walkAssign(st, inLoop)
	case *ast.DeclStmt:
		s.walkDecl(st, inLoop)
	case *ast.ExprStmt:
		s.inspectSinks(st.X, inLoop)
	case *ast.ReturnStmt:
		for _, r := range st.Results {
			s.inspectSinks(r, inLoop)
		}
	case *ast.GoStmt:
		s.inspectSinks(st.Call, inLoop)
	case *ast.DeferStmt:
		s.inspectSinks(st.Call, inLoop)
	case *ast.SendStmt:
		s.inspectSinks(st.Value, inLoop)
	case *ast.IfStmt:
		s.walkIf(st, inLoop)
	case *ast.SwitchStmt:
		s.walkSwitch(st, inLoop)
	case *ast.TypeSwitchStmt:
		if st.Init != nil {
			s.walkStmt(st.Init, inLoop)
		}
		s.walkStmt(st.Assign, inLoop)
		s.walkBlock(st.Body.List, inLoop)
	case *ast.SelectStmt:
		s.walkBlock(st.Body.List, inLoop)
	case *ast.CommClause:
		if st.Comm != nil {
			s.walkStmt(st.Comm, inLoop)
		}
		s.walkBlock(st.Body, inLoop)
	case *ast.CaseClause:
		s.walkBlock(st.Body, inLoop)
	case *ast.ForStmt:
		s.walkFor(st, inLoop)
	case *ast.RangeStmt:
		s.walkRange(st, inLoop)
	}
}

func (s *goFuncScan) walkAssign(st *ast.AssignStmt, inLoop bool) {
	for _, rhs := range st.Rhs {
		s.inspectSinks(rhs, inLoop)
	}
	if isCompoundArith(st.Tok) {
		for _, rhs := range st.Rhs {
			if refs := exprTaints(rhs, s.taint); len(refs) > 0 {
				s.addRows(st.Pos(), refs, SinkArithmetic, st.Tok.String())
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
		s.assignValue(st.Pos(), ident.Name, rhs, hasErr)
	}
}

func (s *goFuncScan) walkDecl(st *ast.DeclStmt, inLoop bool) {
	gd, ok := st.Decl.(*ast.GenDecl)
	if !ok {
		return
	}
	for _, spec := range gd.Specs {
		vs, ok := spec.(*ast.ValueSpec)
		if !ok {
			continue
		}
		for _, val := range vs.Values {
			s.inspectSinks(val, inLoop)
		}
		hasErr := slices.ContainsFunc(vs.Names, func(id *ast.Ident) bool { return isErrName(id.Name) })
		for i, name := range vs.Names {
			if i < len(vs.Values) {
				s.assignValue(st.Pos(), name.Name, vs.Values[i], hasErr)
			} else if len(vs.Values) == 1 {
				s.assignValue(st.Pos(), name.Name, vs.Values[0], hasErr)
			}
		}
	}
}

func (s *goFuncScan) walkIf(st *ast.IfStmt, inLoop bool) {
	if st.Init != nil {
		s.walkStmt(st.Init, inLoop)
	}
	s.inspectSinks(st.Cond, inLoop)
	s.recordIfGuards(st)
	s.walkBlock(st.Body.List, inLoop)
	if st.Else != nil {
		s.walkStmt(st.Else, inLoop)
	}
}

// recordIfGuards records what an if condition guards, and over which range.
func (s *goFuncScan) recordIfGuards(st *ast.IfStmt) {
	condVars := referencedVarNames(st.Cond, s.taint)
	bodyExits := blockExits(st.Body)
	elseExits := stmtExits(st.Else)
	if len(condVars) > 0 {
		desc := "if-check"
		if isContainmentCheck(st.Cond) {
			desc = "containment-check"
		}
		if bodyExits {
			s.recordGuards(st.Body.End(), 0, condVars, desc)
		} else {
			// Non-exiting if: guard applies ONLY inside the then-body, never in else or after the if.
			s.recordGuards(st.Body.Pos(), st.Body.End(), condVars, desc)
			if elseExits {
				s.recordGuards(st.End(), 0, condVars, desc)
			}
		}
	} else if errVar, ok := checkedErrVar(st.Cond); ok && bodyExits {
		s.recordGuards(st.Body.End(), 0, s.errValidators[errVar], "validation-err-check")
	}
}

func (s *goFuncScan) walkSwitch(st *ast.SwitchStmt, inLoop bool) {
	if st.Init != nil {
		s.walkStmt(st.Init, inLoop)
	}
	if st.Tag != nil {
		s.inspectSinks(st.Tag, inLoop)
		tagVars := referencedVarNames(st.Tag, s.taint)
		end := st.Body.End()
		if switchDefaultExits(st.Body) {
			end = 0
		}
		s.recordGuards(st.Body.Pos(), end, tagVars, "switch-allowlist")
	}
	s.walkBlock(st.Body.List, inLoop)
}

// walkFor treats an input in the loop condition as a bound and as the loop variable's source.
func (s *goFuncScan) walkFor(st *ast.ForStmt, inLoop bool) {
	if st.Init != nil {
		s.walkStmt(st.Init, inLoop)
	}
	if st.Cond != nil {
		s.inspectSinks(st.Cond, inLoop)
		if refs := exprTaints(st.Cond, s.taint); len(refs) > 0 {
			s.addRows(st.Cond.Pos(), refs, SinkBoundedLoopAlloc, "for-loop")
			if as, ok := st.Init.(*ast.AssignStmt); ok {
				for _, lhs := range as.Lhs {
					if id, ok := lhs.(*ast.Ident); ok && id.Name != "_" {
						s.taint[id.Name] = refs[0].info
					}
				}
			}
		}
	}
	if st.Post != nil {
		s.walkStmt(st.Post, true)
	}
	s.walkBlock(st.Body.List, true)
}

func (s *goFuncScan) walkRange(st *ast.RangeStmt, inLoop bool) {
	s.inspectSinks(st.X, inLoop)
	if refs := exprTaints(st.X, s.taint); len(refs) > 0 {
		s.addRows(st.X.Pos(), refs, SinkBoundedLoopAlloc, "for-range")
		if k, ok := st.Key.(*ast.Ident); ok && k.Name != "_" {
			s.taint[k.Name] = refs[0].info
		}
		if v, ok := st.Value.(*ast.Ident); ok && v.Name != "_" {
			s.taint[v.Name] = refs[0].info
		}
	}
	s.walkBlock(st.Body.List, true)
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

func isErrName(name string) bool { return name == "err" || strings.HasSuffix(name, "Err") }

func lhsHasErr(lhs []ast.Expr) bool {
	for _, e := range lhs {
		if id, ok := e.(*ast.Ident); ok && isErrName(id.Name) {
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

// checkCallSink reports the inputs that reach a call, when the call is a sink.
func (s *goFuncScan) checkCallSink(call *ast.CallExpr) {
	if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "make" && len(call.Args) >= 2 {
		if refs := argsTaints(call.Args[1:], s.taint); len(refs) > 0 {
			s.addRows(call.Pos(), refs, SinkBoundedLoopAlloc, "make")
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

	kind, args := callSink(pkg, method, call.Args, s.respWriters)
	if kind == "" && method == "In" && s.usesTime {
		kind, args = SinkTimezone, call.Args
	}
	if refs := argsTaints(args, s.taint); len(refs) > 0 {
		s.addRows(call.Pos(), refs, kind, full)
	}
}

// callSink says which sink a call is and which of its arguments reach it. The first match wins.
func callSink(pkg, method string, args []ast.Expr, respWriters map[string]bool) (string, []ast.Expr) {
	switch {
	case isFilesystemSink(pkg, method):
		return SinkFilesystemPath, args
	case isExecSink(pkg, method):
		return SinkExec, args
	case isSQLSink(method):
		return SinkSQL, sqlQueryArg(method, args)
	case isNetworkSink(pkg, method):
		return SinkNetworkURL, args
	case isTemplateSink(pkg, method, args, respWriters):
		return SinkTemplateHTML, args
	case isDeserializationSink(pkg, method):
		return SinkDeserialization, args
	case isRegexSink(pkg, method):
		return SinkRegex, args[:min(1, len(args))]
	case isCaseLocaleSink(pkg, method):
		return SinkCaseLocale, args
	case isTimezoneSink(pkg, method):
		return SinkTimezone, args
	}
	return "", nil
}

// sqlQueryArg is the query text alone: bound parameters are not a sink.
func sqlQueryArg(method string, args []ast.Expr) []ast.Expr {
	qIdx := 0
	if strings.HasSuffix(method, "Context") {
		qIdx = 1
	}
	if qIdx < len(args) {
		return args[qIdx : qIdx+1]
	}
	return nil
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
	return false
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
