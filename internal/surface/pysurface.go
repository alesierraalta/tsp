package surface

import (
	"fmt"
	"strings"

	"github.com/alesierraalta/tsp/internal/gitdiff"
)

// notePythonIndentation names what the indentation scan cannot see.
const notePythonIndentation = "python rows come from an indentation scan of def bodies: comments, docstrings and string literals are dropped while f-string expressions are read, but statements at module level, outside any def, are not measured, and generated code, decorators that replace a body, attribute aliasing across objects and taint crossing a function boundary are not tracked (heuristic)"

// pyLexer reads Python tokens, dropping comments and the text of strings.
type pyLexer struct {
	src       string
	pos       int
	line      int
	lineStart int
	fail      string
	toks      []srcTok
}

// lexPy tokenizes a file; a non-empty reason names the construct that never closes.
func lexPy(src []byte) ([]srcTok, string) {
	l := &pyLexer{src: string(src), line: 1}
	if !l.lex() {
		return nil, l.fail
	}
	return l.toks, ""
}

func (l *pyLexer) at(offset int) byte {
	if l.pos+offset >= len(l.src) {
		return 0
	}
	return l.src[l.pos+offset]
}

func (l *pyLexer) column(pos int) int { return pos - l.lineStart }

func (l *pyLexer) push(kind srcTokKind, text string, line, col int) {
	l.toks = append(l.toks, srcTok{kind: kind, text: text, line: line, col: col})
}

func (l *pyLexer) lex() bool {
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		switch {
		case c == '\n':
			l.pos++
			l.line++
			l.lineStart = l.pos
		case c == ' ' || c == '\t' || c == '\r' || c == '\f' || c == '\v':
			l.pos++
		case c == '#':
			for l.pos < len(l.src) && l.src[l.pos] != '\n' {
				l.pos++
			}
		case c == '\\' && (l.at(1) == '\n' || (l.at(1) == '\r' && l.at(2) == '\n')):
			l.pos++
			if l.src[l.pos] == '\r' {
				l.pos++
			}
			l.pos++
			l.line++
			l.lineStart = l.pos
		case c == '\'' || c == '"':
			if !l.lexString("") {
				return false
			}
		case isIdentStart(c):
			col := l.column(l.pos)
			start := l.pos
			for l.pos < len(l.src) && isIdentPart(l.src[l.pos]) {
				l.pos++
			}
			word := l.src[start:l.pos]
			if l.pos < len(l.src) && (l.src[l.pos] == '\'' || l.src[l.pos] == '"') && isPyStringPrefix(word) {
				if !l.lexString(strings.ToLower(word)) {
					return false
				}
				continue
			}
			l.push(tokIdent, word, l.line, col)
		case c >= '0' && c <= '9':
			col := l.column(l.pos)
			start := l.pos
			for l.pos < len(l.src) && (isIdentPart(l.src[l.pos]) || l.src[l.pos] == '.') {
				l.pos++
			}
			l.push(tokNumber, l.src[start:l.pos], l.line, col)
		default:
			col := l.column(l.pos)
			op := l.punct()
			l.push(tokPunct, op, l.line, col)
			l.pos += len(op)
		}
	}
	return true
}

var pyOperators = []string{
	"**=", "//=", ">>=", "<<=", "...", "**", "//", "==", "!=", "<=", ">=", "->", ":=",
	"+=", "-=", "*=", "/=", "%=", "|=", "&=", "^=", "<<", ">>",
}

func (l *pyLexer) punct() string {
	rest := l.src[l.pos:]
	for _, op := range pyOperators {
		if strings.HasPrefix(rest, op) {
			return op
		}
	}
	return rest[:1]
}

// lexString reads a quoted string, and the expressions of an f-string, which are code.
func (l *pyLexer) lexString(prefix string) bool {
	line := l.line
	col := l.column(l.pos)
	quote := l.src[l.pos]
	triple := strings.HasPrefix(l.src[l.pos:], strings.Repeat(string(quote), 3))
	delim := string(quote)
	if triple {
		delim = strings.Repeat(string(quote), 3)
	}
	l.pos += len(delim)
	format := strings.Contains(prefix, "f")
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		switch {
		case c == '\\':
			l.pos += 2
		case strings.HasPrefix(l.src[l.pos:], delim):
			l.pos += len(delim)
			l.push(tokString, "", line, col)
			return true
		case format && c == '{' && l.at(1) == '{':
			l.pos += 2
		case format && c == '}' && l.at(1) == '}':
			l.pos += 2
		case format && c == '{':
			l.pos++
			if !l.lexExpression() {
				return false
			}
		case c == '\n':
			if !triple {
				l.fail = "unterminated string"
				return false
			}
			l.pos++
			l.line++
			l.lineStart = l.pos
		default:
			l.pos++
		}
	}
	l.fail = "unterminated string"
	return false
}

// lexExpression reads the tokens of one f-string {...} hole, up to its closing brace.
func (l *pyLexer) lexExpression() bool {
	depth := 0
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		switch {
		case c == '}':
			if depth == 0 {
				l.pos++
				return true
			}
			depth--
			l.push(tokPunct, "}", l.line, l.column(l.pos))
			l.pos++
		case c == '{':
			depth++
			l.push(tokPunct, "{", l.line, l.column(l.pos))
			l.pos++
		case c == '\'' || c == '"':
			if !l.lexString("") {
				return false
			}
		case c == '\n':
			return false
		case c == ' ' || c == '\t':
			l.pos++
		case isIdentStart(c):
			col := l.column(l.pos)
			start := l.pos
			for l.pos < len(l.src) && isIdentPart(l.src[l.pos]) {
				l.pos++
			}
			l.push(tokIdent, l.src[start:l.pos], l.line, col)
		case c == ':' || c == '!' || c == '=' || c == '.' || c == ',' || c == '(' || c == ')' || c == '[' || c == ']':
			l.push(tokPunct, string(c), l.line, l.column(l.pos))
			l.pos++
		default:
			l.pos++
		}
	}
	return false
}

func isPyStringPrefix(word string) bool {
	switch strings.ToLower(word) {
	case "r", "b", "u", "f", "rb", "br", "fr", "rf", "fb", "bf":
		return true
	}
	return false
}

// pyLine is one logical line: a statement, with the indentation that scopes it.
type pyLine struct {
	num    int
	indent int
	toks   []srcTok
}

// pyLogicalLines joins the physical lines of a continued statement and keeps its first line number.
func pyLogicalLines(toks []srcTok) []pyLine {
	var lines []pyLine
	depth := 0
	previous := 0
	var current []srcTok
	flush := func() {
		if len(current) > 0 {
			lines = append(lines, pyLine{num: current[0].line, indent: current[0].col, toks: current})
			current = nil
		}
	}
	for _, t := range toks {
		if len(current) > 0 && depth == 0 && t.line > previous {
			flush()
		}
		current = append(current, t)
		if t.kind == tokPunct {
			switch t.text {
			case "(", "[", "{":
				depth++
			case ")", "]", "}":
				if depth > 0 {
					depth--
				}
			}
		}
		previous = t.line
	}
	flush()
	return lines
}

// pyFunc is one function a change touches: its dotted name, parameters and body line range.
type pyFunc struct {
	name   string
	params []string
	first  int
	last   int
	method bool
}

// pyFuncs finds every def, naming a method after the class that holds it. A def whose body starts on
// its own header line comes back with that body as an extra line, after every line it was read from.
func pyFuncs(lines []pyLine) ([]pyFunc, []pyLine) {
	type scope struct {
		indent int
		name   string
	}
	var out []pyFunc
	var inline []pyLine
	var scopes []scope
	for i, line := range lines {
		for len(scopes) > 0 && line.indent <= scopes[len(scopes)-1].indent {
			scopes = scopes[:len(scopes)-1]
		}
		if name, ok := pyClassHeader(line); ok {
			scopes = append(scopes, scope{indent: line.indent, name: name})
			continue
		}
		name, params, colon, ok := pyDefHeader(line)
		if !ok {
			continue
		}
		end := i + 1
		for end < len(lines) && lines[end].indent > line.indent {
			end++
		}
		full := name
		if len(scopes) > 0 {
			full = scopes[len(scopes)-1].name + "." + name
		}
		f := pyFunc{
			name:   full,
			params: params,
			first:  i + 1,
			last:   end,
			method: len(scopes) > 0,
		}
		if body := line.toks[colon+1:]; len(body) > 0 {
			f.first = len(lines) + len(inline)
			f.last = f.first + 1
			inline = append(inline, pyLine{num: line.num, indent: line.indent + 1, toks: body})
		}
		out = append(out, f)
	}
	return out, inline
}

func pyClassHeader(line pyLine) (string, bool) {
	if len(line.toks) < 2 || !line.toks[0].word("class") || line.toks[1].kind != tokIdent {
		return "", false
	}
	return line.toks[1].text, true
}

// pyDefHeader reads a def header: its name, its bound parameters and the colon that closes it, so an
// annotation after the parameter list is not read as the signature.
func pyDefHeader(line pyLine) (string, []string, int, bool) {
	toks := line.toks
	i := 0
	if i < len(toks) && toks[i].word("async") {
		i++
	}
	if i+1 >= len(toks) || !toks[i].word("def") || toks[i+1].kind != tokIdent {
		return "", nil, 0, false
	}
	name := toks[i+1].text
	i += 2
	if i >= len(toks) || !toks[i].is("(") {
		return "", nil, 0, false
	}
	closeIdx := matchingClose(toks, i)
	if closeIdx < 0 {
		return "", nil, 0, false
	}
	colon := pyHeaderColon(toks, closeIdx+1)
	if colon < 0 {
		return "", nil, 0, false
	}
	return name, pyParamNames(toks, i, closeIdx), colon, true
}

// pyHeaderColon finds the colon that ends a def header, stepping over a `-> annotation`.
func pyHeaderColon(toks []srcTok, from int) int {
	if from < len(toks) && toks[from].is(":") {
		return from
	}
	if from >= len(toks) || !toks[from].is("->") {
		return -1
	}
	depth := 0
	for i := from + 1; i < len(toks); i++ {
		if toks[i].kind != tokPunct {
			continue
		}
		switch toks[i].text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		case ":":
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// pyParamNames reads the bound names of a parameter list, skipping defaults and annotations.
func pyParamNames(toks []srcTok, open, closeIdx int) []string {
	var names []string
	depth := 0
	start := open + 1
	for i := open + 1; i <= closeIdx; i++ {
		if i == closeIdx || (depth == 0 && toks[i].is(",")) {
			if name := pyParamName(toks, start, i); name != "" {
				names = append(names, name)
			}
			start = i + 1
			continue
		}
		if toks[i].kind == tokPunct {
			switch toks[i].text {
			case "(", "[", "{":
				depth++
			case ")", "]", "}":
				depth--
			}
		}
	}
	return names
}

func pyParamName(toks []srcTok, from, to int) string {
	if from >= to || toks[from].kind != tokIdent {
		return ""
	}
	switch toks[from].text {
	case "self", "cls":
		return ""
	}
	return toks[from].text
}

// analyzePyFile lists the input-to-sink rows of the Python functions a change touches; a non-empty
// reason names why the file could not be read.
func analyzePyFile(rel string, src []byte, changed []gitdiff.Range) ([]Row, string) {
	toks, reason := lexPy(src)
	if reason != "" {
		return nil, reason
	}
	lines := pyLogicalLines(toks)
	funcs, inline := pyFuncs(lines)
	lines = append(lines, inline...)
	whole := gitdiff.WholeFile(changed)
	var rows []Row
	for _, f := range funcs {
		if f.last <= f.first {
			continue
		}
		first, last := lines[f.first].num, lines[f.last-1].num
		if !whole && !overlapsAny(first, last, changed) {
			continue
		}
		rows = append(rows, newPyWalker(rel, lines, f).analyze()...)
	}
	return rows, ""
}

// pyWalker holds the taint, guards and rows of one Python function.
type pyWalker struct {
	rel    string
	name   string
	lines  []pyLine
	first  int
	last   int
	taint  map[string]taintInfo
	guards map[string][]lineGuard
	rows   []Row
	seen   map[string]bool
}

func newPyWalker(rel string, lines []pyLine, f pyFunc) *pyWalker {
	w := &pyWalker{
		rel:    rel,
		name:   f.name,
		lines:  lines,
		first:  f.first,
		last:   f.last,
		taint:  map[string]taintInfo{},
		guards: map[string][]lineGuard{},
		seen:   map[string]bool{},
	}
	for _, p := range f.params {
		if pyHTTPSource(p) {
			w.taint[p] = taintInfo{root: p, origin: "http"}
			continue
		}
		w.taint[p] = taintInfo{root: p, origin: "param"}
	}
	if f.method {
		w.taint["self"] = taintInfo{root: "self", origin: "receiver"}
	}
	return w
}

func (w *pyWalker) analyze() []Row {
	w.walk(w.first, w.last, false)
	return w.rows
}

func (w *pyWalker) walk(from, to int, inLoop bool) {
	for i := from; i < to; {
		line := w.lines[i]
		if _, _, _, ok := pyDefHeader(line); ok {
			i = w.blockEnd(i, to)
			continue
		}
		if _, ok := pyClassHeader(line); ok {
			i = w.blockEnd(i, to)
			continue
		}
		switch pyFirstWord(line.toks) {
		case "for":
			i = w.walkFor(i, to)
		case "while":
			i = w.walkWhile(i, to)
		case "if", "elif":
			i = w.walkIf(i, to, inLoop)
		default:
			w.statement(i, inLoop)
			i++
		}
	}
}

// blockEnd returns the index after the indented block that starts at line i.
func (w *pyWalker) blockEnd(i, to int) int {
	indent := w.lines[i].indent
	end := i + 1
	for end < to && w.lines[end].indent > indent {
		end++
	}
	return end
}

func (w *pyWalker) walkFor(i, to int) int {
	line := w.lines[i]
	toks := line.toks
	in := pyFindWord(toks, "in")
	if in < 0 {
		w.statement(i, false)
		return i + 1
	}
	targets := pyIdents(toks[1:in])
	expr := pyDropTrailingColon(toks[in+1:])
	w.scanTokens(expr, line.num, true)
	refs := w.refsSpan(expr, line.num)
	if len(refs) > 0 {
		w.addRows(line.num, refs, SinkBoundedLoopAlloc, "for")
		for _, target := range targets {
			w.taint[target] = refs[0].info
		}
	}
	end := w.blockEnd(i, to)
	w.walk(i+1, end, true)
	return pySkipElse(w, end, to)
}

func (w *pyWalker) walkWhile(i, to int) int {
	line := w.lines[i]
	cond := pyDropTrailingColon(line.toks[1:])
	w.scanTokens(cond, line.num, false)
	if refs := w.refsSpan(cond, line.num); len(refs) > 0 {
		w.addRows(line.num, refs, SinkBoundedLoopAlloc, "while")
	}
	end := w.blockEnd(i, to)
	w.walk(i+1, end, true)
	return pySkipElse(w, end, to)
}

func (w *pyWalker) walkIf(i, to int, inLoop bool) int {
	line := w.lines[i]
	cond := pyDropTrailingColon(line.toks[1:])
	w.scanTokens(cond, line.num, inLoop)
	refs := w.refsSpan(cond, line.num)
	desc := "if-check"
	if pyContainment(cond) {
		desc = "containment-check"
	}
	end := w.blockEnd(i, to)
	if end > i+1 {
		startLine := w.lines[i+1].num
		endLine := w.lines[end-1].num
		exits := w.blockExits(i+1, end)
		for _, name := range varNamesOf(refs) {
			if exits {
				w.recordGuard(name, endLine, 0, desc)
			} else {
				w.recordGuard(name, startLine, endLine, desc)
			}
		}
		w.walk(i+1, end, inLoop)
	}
	return pySkipElse(w, end, to)
}

// pySkipElse walks an elif or else arm, whose body is not covered by the guard of the if above.
func pySkipElse(w *pyWalker, at, to int) int {
	next := at
	for next < to {
		switch pyFirstWord(w.lines[next].toks) {
		case "elif":
			next = w.walkIf(next, to, false)
		case "else":
			end := w.blockEnd(next, to)
			if end > next+1 {
				w.walk(next+1, end, false)
			}
			next = end
		default:
			return next
		}
	}
	return next
}

func (w *pyWalker) blockExits(from, to int) bool {
	if from >= to {
		return false
	}
	switch pyFirstWord(w.lines[to-1].toks) {
	case "return", "raise", "continue", "break":
		return true
	}
	return false
}

func (w *pyWalker) statement(i int, inLoop bool) {
	line := w.lines[i]
	toks := line.toks
	switch pyFirstWord(toks) {
	case "assert":
		cond := pyDropTrailingColon(toks[1:])
		w.scanTokens(cond, line.num, inLoop)
		for _, name := range varNamesOf(w.refsSpan(cond, line.num)) {
			w.recordGuard(name, line.num, 0, "assert")
		}
		return
	case "return", "yield", "raise", "print", "del", "global", "nonlocal", "pass", "import", "from", "await":
		w.scanTokens(toks[1:], line.num, inLoop)
		return
	}
	if name, member, op, rhsFrom, ok := pyAssignment(toks); ok {
		if member {
			w.scanTokens(toks[rhsFrom:], line.num, inLoop)
			return
		}
		w.assign(name, op, toks[rhsFrom:], line.num, inLoop)
		return
	}
	w.scanTokens(toks, line.num, inLoop)
}

func (w *pyWalker) assign(name, op string, rhs []srcTok, line int, inLoop bool) {
	w.scanTokens(rhs, line, inLoop)
	refs := w.refsSpan(rhs, line)
	if isPyCompound(op) && len(refs) > 0 {
		w.addRows(line, refs, SinkArithmetic, op)
	}
	delete(w.guards, name)
	if len(refs) == 0 {
		delete(w.taint, name)
		return
	}
	w.taint[name] = refs[0].info
	if guard := pySanitizerCall(rhs); guard != "" {
		w.recordGuard(name, line, 0, guard)
		return
	}
	if guard := w.allGuarded(line, refs); guard != "" {
		w.recordGuard(name, line, 0, guard)
	}
}

func (w *pyWalker) scanTokens(toks []srcTok, line int, inLoop bool) {
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.kind == tokPunct {
			switch t.text {
			case "/", "//", "%":
				if refs := w.refsSpan(toks[i+1:pyDivisorEnd(toks, i+1)], line); len(refs) > 0 {
					w.addRows(line, refs, SinkArithmetic, t.text)
				}
			case "+", "-", "*":
				if inLoop {
					if refs := w.refsSpan(toks, line); len(refs) > 0 {
						w.addRows(line, refs, SinkArithmetic, t.text)
					}
				}
			}
			continue
		}
		if t.kind != tokIdent {
			continue
		}
		chain, next := chainAt(toks, i)
		if next < len(toks) && toks[next].is("(") {
			w.checkCall(toks, i, chain, next, line)
		}
		if len(chain) > 1 {
			i = next - 1
		}
	}
}

func (w *pyWalker) checkCall(stmt []srcTok, start int, chain []string, open, line int) {
	spec, ok := pySink(chain)
	if !ok {
		return
	}
	sink := strings.Join(chain, ".")
	if spec.receiver {
		w.addRows(line, w.refsSpan(stmt[pyOperandStart(stmt, start-1):start], line), spec.kind, sink)
	}
	for _, span := range pyArgSpans(stmt, open, spec.args) {
		w.addRows(line, w.refsSpan(stmt[span[0]:span[1]], line), spec.kind, sink)
	}
}

// refsSpan returns every tainted variable and inline source a token span mentions.
func (w *pyWalker) refsSpan(toks []srcTok, line int) []taintedRef {
	var out []taintedRef
	seen := map[string]bool{}
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.kind != tokIdent {
			continue
		}
		chain, next := chainAt(toks, i)
		if len(chain) > 1 {
			if root, origin, ok := pySourceChain(chain); ok {
				key := origin + "|" + root
				if !seen[key] {
					seen[key] = true
					out = append(out, taintedRef{info: taintInfo{root: root, origin: origin}})
				}
				i = next - 1
				continue
			}
		}
		if t.text == "input" && next < len(toks) && toks[next].is("(") {
			if !seen["cli|input"] {
				seen["cli|input"] = true
				out = append(out, taintedRef{info: taintInfo{root: "input", origin: "cli"}})
			}
			continue
		}
		if ti, ok := w.taint[t.text]; ok && !seen["var|"+t.text] {
			seen["var|"+t.text] = true
			out = append(out, taintedRef{varName: t.text, info: ti})
		}
	}
	return out
}

func (w *pyWalker) addRows(line int, refs []taintedRef, kind, sink string) {
	for _, ref := range refs {
		guard := ""
		if ref.varName != "" {
			guard = guardAt(w.guards, line, ref.varName)
		}
		key := fmt.Sprintf("%d:%s:%s:%s:%s:%s:%t", line, w.name, ref.varName, ref.info.root, kind, sink, guard != "")
		if w.seen[key] {
			continue
		}
		w.seen[key] = true
		w.rows = append(w.rows, Row{
			File:     w.rel,
			Line:     line,
			Function: w.name,
			Input:    ref.info.root,
			Origin:   ref.info.origin,
			SinkKind: kind,
			Sink:     sink,
			Guarded:  guard != "",
			Guard:    guard,
			Fidelity: FidelityHeuristic,
			Verdict:  "",
		})
	}
}

func (w *pyWalker) recordGuard(name string, start, end int, desc string) {
	if name == "" {
		return
	}
	w.guards[name] = append(w.guards[name], lineGuard{start: start, end: end, desc: desc})
}

func (w *pyWalker) allGuarded(line int, refs []taintedRef) string {
	first := ""
	for _, ref := range refs {
		if ref.varName == "" {
			return ""
		}
		found := guardAt(w.guards, line, ref.varName)
		if found == "" {
			return ""
		}
		if first == "" {
			first = found
		}
	}
	return first
}

// pyAssignment reads the bound name and the right-hand side of an assignment statement.
func pyAssignment(toks []srcTok) (name string, member bool, op string, rhsFrom int, ok bool) {
	depth := 0
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t.kind != tokPunct {
			continue
		}
		switch t.text {
		case "(", "[", "{":
			depth++
			continue
		case ")", "]", "}":
			depth--
			continue
		}
		if depth != 0 || !isPyAssignOp(t.text) || i == 0 {
			continue
		}
		lhs := toks[:i]
		if lhs[0].kind != tokIdent {
			return "", false, "", 0, false
		}
		switch lhs[0].text {
		case "if", "for", "while", "with", "return", "assert", "del", "print", "lambda", "yield":
			return "", false, "", 0, false
		}
		return lhs[0].text, len(lhs) > 1 && lhs[1].is("."), t.text, i + 1, true
	}
	return "", false, "", 0, false
}

func isPyAssignOp(op string) bool {
	switch op {
	case "=", "+=", "-=", "*=", "/=", "//=", "%=", "**=", "|=", "&=", "^=", ">>=", "<<=":
		return true
	}
	return false
}

func isPyCompound(op string) bool {
	switch op {
	case "+=", "-=", "*=", "/=", "//=", "%=", "**=":
		return true
	}
	return false
}

// pySanitizerCall reports the sanitizing call an expression is made of, or "".
func pySanitizerCall(toks []srcTok) string {
	if len(toks) == 0 {
		return ""
	}
	chain, next := chainAt(toks, 0)
	if len(chain) == 0 || next >= len(toks) || !toks[next].is("(") {
		return ""
	}
	if matchingClose(toks, next) != len(toks)-1 {
		return ""
	}
	return pySanitizer(chain)
}

func pySanitizer(chain []string) string {
	if len(chain) == 0 {
		return ""
	}
	last := chain[len(chain)-1]
	switch last {
	case "basename", "realpath", "normpath", "quote", "escape", "clean", "secure_filename",
		"int", "float", "bool", "sanitize", "purify":
		return strings.Join(chain, ".")
	}
	if isValidatorName(last) {
		return strings.Join(chain, ".")
	}
	return ""
}

func pyContainment(cond []srcTok) bool {
	for _, t := range cond {
		if t.kind != tokIdent {
			continue
		}
		switch t.text {
		case "startswith", "endswith", "in", "match", "search", "fullmatch", "isinstance",
			"contains", "__contains__", "index", "find", "count":
			return true
		}
	}
	return false
}

// pySourceChain names the input a dotted chain reads from, when it reads one.
func pySourceChain(chain []string) (root, origin string, ok bool) {
	switch chain[0] {
	case "os":
		if len(chain) >= 2 {
			switch chain[1] {
			case "environ":
				return "os.environ", "env", true
			case "getenv":
				return "os.getenv", "env", true
			}
		}
	case "sys":
		if len(chain) >= 2 {
			switch chain[1] {
			case "argv":
				return "sys.argv", "cli", true
			case "stdin":
				return "sys.stdin", "io", true
			}
		}
	case "request", "req":
		if len(chain) >= 2 && pyHTTPProperty(chain[1]) {
			return chain[0] + "." + chain[1], "http", true
		}
	case "flask":
		if len(chain) >= 2 && chain[1] == "request" {
			return "flask.request", "http", true
		}
	case "event":
		if len(chain) >= 2 && pyHTTPProperty(chain[1]) {
			return "event." + chain[1], "http", true
		}
	}
	return "", "", false
}

func pyHTTPProperty(name string) bool {
	switch name {
	case "args", "form", "json", "data", "files", "values", "cookies", "headers", "GET", "POST",
		"query_params", "body", "params", "query":
		return true
	}
	return false
}

// pyHTTPSource names the parameters a request arrives through.
func pyHTTPSource(name string) bool {
	switch name {
	case "request", "req":
		return true
	}
	return false
}

// pySinkSpec is how one Python sink call is read.
type pySinkSpec struct {
	kind     string
	args     []int
	receiver bool
}

var (
	pyExecNames = map[string]bool{"system": true, "popen": true, "getoutput": true, "getstatusoutput": true, "eval": true, "exec": true, "execv": true, "execvp": true, "spawnv": true, "spawnl": true, "fork": true}
	pySQLNames  = map[string]bool{"execute": true, "executemany": true, "executescript": true, "exec_driver_sql": true}
	pySubproc   = map[string]bool{"subprocess": true, "popen": true}
	pyFileNames = map[string]bool{
		"open": true, "remove": true, "unlink": true, "rmdir": true, "removedirs": true,
		"makedirs": true, "mkdir": true, "listdir": true, "scandir": true, "stat": true,
		"rename": true, "rmtree": true, "copytree": true, "copyfile": true, "move": true,
		"send_file": true, "send_from_directory": true, "walk": true, "glob": true,
	}
	pyHTTPClients  = map[string]bool{"requests": true, "httpx": true, "aiohttp": true, "urllib": true, "urllib3": true, "session": true}
	pyRegexNames   = map[string]bool{"compile": true, "match": true, "search": true, "fullmatch": true, "findall": true, "finditer": true, "sub": true, "subn": true, "split": true}
	pyCaseNames    = map[string]bool{"lower": true, "upper": true, "casefold": true, "title": true, "capitalize": true, "swapcase": true}
	pyDeserObjects = map[string]bool{"pickle": true, "cPickle": true, "yaml": true, "json": true, "marshal": true, "dill": true, "cloudpickle": true, "shelve": true}
)

// pySink reads a call chain as a sensitive sink, or reports that it is not one.
func pySink(chain []string) (pySinkSpec, bool) {
	if len(chain) == 0 {
		return pySinkSpec{}, false
	}
	last := chain[len(chain)-1]
	obj := ""
	if len(chain) > 1 {
		obj = chain[len(chain)-2]
	}
	head := chain[0]

	switch {
	case pyExecNames[last]:
		return pySinkSpec{kind: SinkExec}, true
	case pySubproc[head] && (last == "run" || last == "call" || last == "Popen" || last == "check_output" || last == "check_call"):
		return pySinkSpec{kind: SinkExec}, true
	case pyFileNames[last]:
		return pySinkSpec{kind: SinkFilesystemPath}, true
	case pySQLNames[last]:
		return pySinkSpec{kind: SinkSQL, args: []int{0}}, true
	case pyHTTPClients[head] && (last == "get" || last == "post" || last == "put" || last == "delete" || last == "patch" || last == "head" || last == "request"):
		return pySinkSpec{kind: SinkNetworkURL}, true
	case last == "urlopen" || last == "urlparse" || last == "urlsplit" || last == "urljoin":
		return pySinkSpec{kind: SinkNetworkURL, args: []int{0}}, true
	case last == "render_template_string" || last == "mark_safe" || last == "format_html" || head == "Markup" || head == "HttpResponse":
		return pySinkSpec{kind: SinkTemplateHTML}, true
	case pyDeserObjects[head] && (last == "loads" || last == "load" || last == "unsafe_load" || last == "full_load"):
		return pySinkSpec{kind: SinkDeserialization}, true
	case head == "re" && pyRegexNames[last]:
		return pySinkSpec{kind: SinkRegex, args: []int{0}}, true
	case pyRegexNames[last]:
		return pySinkSpec{kind: SinkRegex, receiver: true}, true
	case pyCaseNames[last]:
		return pySinkSpec{kind: SinkCaseLocale, receiver: true}, true
	case last == "strptime" || last == "astimezone" || last == "utcoffset" || last == "ZoneInfo":
		return pySinkSpec{kind: SinkTimezone}, true
	case obj == "pytz" && last == "timezone":
		return pySinkSpec{kind: SinkTimezone}, true
	case last == "range" || last == "bytearray" || last == "xrange":
		return pySinkSpec{kind: SinkBoundedLoopAlloc, args: []int{0}}, true
	}
	return pySinkSpec{}, false
}

// pyArgSpans returns the token span of each argument the sink cares about.
func pyArgSpans(toks []srcTok, open int, want []int) [][2]int {
	closeIdx := matchingClose(toks, open)
	if closeIdx < 0 {
		return nil
	}
	var spans [][2]int
	depth := 0
	start := open + 1
	index := 0
	for i := open + 1; i <= closeIdx; i++ {
		if i == closeIdx || (depth == 0 && toks[i].is(",")) {
			if want == nil || containsIndex(want, index) {
				spans = append(spans, [2]int{start, i})
			}
			index++
			start = i + 1
			continue
		}
		if toks[i].kind == tokPunct {
			switch toks[i].text {
			case "(", "[", "{":
				depth++
			case ")", "]", "}":
				depth--
			}
		}
	}
	return spans
}

// pyOperandStart finds where the operand a method is called on begins.
func pyOperandStart(toks []srcTok, end int) int {
	j := end
	for j >= 0 {
		switch {
		case toks[j].is("."):
			j--
		case toks[j].is(")") || toks[j].is("]") || toks[j].is("}"):
			open := matchingOpen(toks, j)
			if open < 0 {
				return 0
			}
			j = open - 1
		case toks[j].kind == tokIdent || toks[j].kind == tokString || toks[j].kind == tokNumber:
			j--
		default:
			return j + 1
		}
	}
	return 0
}

func pyDivisorEnd(toks []srcTok, from int) int {
	depth := 0
	for i := from; i < len(toks); i++ {
		t := toks[i]
		if t.kind != tokPunct {
			continue
		}
		switch t.text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			if depth == 0 {
				return i
			}
			depth--
		case ",", ";", "+", "-", "*", "/", "//", "%", "==", "!=", "<", ">", "<=", ">=":
			if depth == 0 {
				return i
			}
		}
	}
	return len(toks)
}

// pyFirstWord names the keyword a statement starts with, ignoring a leading decorator.
func pyFirstWord(toks []srcTok) string {
	if len(toks) == 0 || toks[0].kind != tokIdent {
		return ""
	}
	return toks[0].text
}

// pyFindWord finds the index of a bare keyword at bracket depth zero.
func pyFindWord(toks []srcTok, word string) int {
	depth := 0
	for i, t := range toks {
		if t.kind == tokPunct {
			switch t.text {
			case "(", "[", "{":
				depth++
			case ")", "]", "}":
				depth--
			}
			continue
		}
		if depth == 0 && t.word(word) {
			return i
		}
	}
	return -1
}

func pyIdents(toks []srcTok) []string {
	var out []string
	for _, t := range toks {
		if t.kind == tokIdent && !jsReserved[t.text] {
			out = append(out, t.text)
		}
	}
	return out
}

// pyDropTrailingColon removes the colon that closes a compound statement header.
func pyDropTrailingColon(toks []srcTok) []srcTok {
	if n := len(toks); n > 0 && toks[n-1].is(":") {
		return toks[:n-1]
	}
	return toks
}
