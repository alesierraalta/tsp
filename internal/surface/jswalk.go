package surface

import (
	"fmt"
	"sort"
	"strings"

	"github.com/alesierraalta/tsp/internal/gitdiff"
)

// analyzeJSFile lists the input-to-sink rows of the JavaScript or TypeScript functions a change
// touches; a non-empty reason names why the file could not be read.
func analyzeJSFile(rel string, src []byte, changed []gitdiff.Range) ([]Row, string) {
	toks, reason := lexJS(src)
	if reason != "" {
		return nil, reason
	}
	whole := gitdiff.WholeFile(changed)
	funcs := jsFunctions(toks)
	var rows []Row
	for _, f := range funcs {
		if f.to <= f.from {
			continue
		}
		first, last := spanLines(toks, f.from, f.to)
		if first == 0 {
			continue
		}
		if !whole && !overlapsAny(first, last, changed) {
			continue
		}
		rows = append(rows, newJSWalker(rel, toks, f, jsNestedFuncs(funcs, f)).analyze()...)
	}
	return rows, ""
}

// jsNestedFuncs returns the functions whose bodies sit inside parent's body. jsFunctions leaves them in
// source order, so the scan starts at the first one after the parent's body and stops at the first one
// that begins outside it.
func jsNestedFuncs(funcs []jsFunc, parent jsFunc) []jsFunc {
	var nested []jsFunc
	lo := sort.Search(len(funcs), func(i int) bool { return funcs[i].from > parent.from })
	for _, f := range funcs[lo:] {
		if f.from >= parent.to {
			break
		}
		if f.to <= parent.to {
			nested = append(nested, f)
		}
	}
	return nested
}

// jsWalker holds the taint, guards and rows of one function.
type jsWalker struct {
	rel        string
	name       string
	toks       []srcTok
	bodyFrom   int
	bodyTo     int
	children   []jsFunc
	taint      map[string]taintInfo
	guards     map[string][]lineGuard
	resWriters map[string]bool
	httpVars   map[string]bool
	rows       []Row
	seen       map[string]bool
}

func newJSWalker(rel string, toks []srcTok, f jsFunc, children []jsFunc) *jsWalker {
	w := &jsWalker{
		rel:        rel,
		name:       f.name,
		toks:       toks,
		bodyFrom:   f.from,
		bodyTo:     f.to,
		children:   children,
		taint:      map[string]taintInfo{},
		guards:     map[string][]lineGuard{},
		resWriters: map[string]bool{},
		httpVars:   map[string]bool{},
		seen:       map[string]bool{},
	}
	for _, p := range f.params {
		switch {
		case jsHTTPSource(p):
			w.httpVars[p] = true
		case jsResponseWriter(p):
			w.resWriters[p] = true
		default:
			w.taint[p] = taintInfo{root: p, origin: "param"}
		}
	}
	if f.method {
		w.taint["this"] = taintInfo{root: "this", origin: "receiver"}
	}
	return w
}

func (w *jsWalker) analyze() []Row {
	w.walk(w.bodyFrom, w.bodyTo, false)
	return w.rows
}

func (w *jsWalker) walk(from, to int, inLoop bool) {
	for i := from; i < to; {
		if end, ok := w.childEnd(i); ok {
			i = end
			continue
		}
		t := w.toks[i]
		if t.kind != tokIdent {
			i++
			continue
		}
		switch t.text {
		case "if":
			if next, ok := w.walkIf(i, to, inLoop); ok {
				i = next
				continue
			}
		case "for":
			if next, ok := w.walkFor(i, to, inLoop); ok {
				i = next
				continue
			}
		case "while":
			if next, ok := w.walkWhile(i, to, inLoop); ok {
				i = next
				continue
			}
		case "do":
			if next, ok := w.walkDo(i, to); ok {
				i = next
				continue
			}
		case "switch":
			if next, ok := w.walkBody(i, to, inLoop); ok {
				i = next
				continue
			}
		case "try":
			if next, ok := w.walkTry(i, to, inLoop); ok {
				i = next
				continue
			}
		case "class":
			if end := w.skipClass(i, to); end > i {
				i = end
				continue
			}
		case "const", "let", "var":
			if next, ok := w.walkDecl(i, to, inLoop); ok {
				i = next
				continue
			}
		}
		if next, ok := w.walkAssign(i, to, inLoop); ok {
			i = next
			continue
		}
		end := stmtEnd(w.toks, i, to)
		if end <= i {
			i++
			continue
		}
		w.scanExpr(i, end, inLoop)
		i = end
	}
}

func (w *jsWalker) childEnd(i int) (int, bool) {
	for _, c := range w.children {
		if c.from == i {
			return c.to + 1, true
		}
	}
	return 0, false
}

// blockAt returns the span of the block or single statement at i, and the index after it.
func (w *jsWalker) blockAt(i, to int) (int, int, int, bool) {
	if i >= to {
		return 0, 0, i, false
	}
	if w.toks[i].is("{") {
		end := matchingClose(w.toks, i)
		if end < 0 {
			return 0, 0, i, false
		}
		return i + 1, end, end + 1, true
	}
	end := stmtEnd(w.toks, i, to)
	if end <= i {
		return 0, 0, i, false
	}
	return i, end, end, true
}

func (w *jsWalker) walkIf(i, to int, inLoop bool) (int, bool) {
	if i+1 >= to || !w.toks[i+1].is("(") {
		return i, false
	}
	condOpen := i + 1
	condClose := matchingClose(w.toks, condOpen)
	if condClose < 0 {
		return i, false
	}
	w.scanExpr(condOpen+1, condClose, inLoop)
	condVars := varNamesOf(w.refs(condOpen+1, condClose))
	from, bodyTo, after, ok := w.blockAt(condClose+1, to)
	if !ok {
		return i, false
	}
	desc := "if-check"
	if w.containment(condOpen+1, condClose) {
		desc = "containment-check"
	}
	startLine, endLine := spanLines(w.toks, from, bodyTo)
	if endLine == 0 {
		endLine = startLine
	}
	exits := w.exits(from, bodyTo)
	for _, name := range condVars {
		if exits {
			w.recordGuard(name, endLine, 0, desc)
		} else {
			w.recordGuard(name, startLine, endLine, desc)
		}
	}
	w.walk(from, bodyTo, inLoop)
	next := after
	if next < to && w.toks[next].word("else") {
		start := next + 1
		if start < to && w.toks[start].word("if") {
			if end, ok := w.walkIf(start, to, inLoop); ok {
				next = end
			}
		} else if eFrom, eTo, eAfter, ok := w.blockAt(start, to); ok {
			_, elseEnd := spanLines(w.toks, eFrom, eTo)
			w.walk(eFrom, eTo, inLoop)
			if !exits && w.exits(eFrom, eTo) {
				for _, name := range condVars {
					w.recordGuard(name, elseEnd, 0, desc)
				}
			}
			next = eAfter
		}
	}
	return next, true
}

func (w *jsWalker) walkFor(i, to int, inLoop bool) (int, bool) {
	if i+1 >= to || !w.toks[i+1].is("(") {
		return i, false
	}
	header := i + 1
	headerClose := matchingClose(w.toks, header)
	if headerClose < 0 {
		return i, false
	}
	w.scanExpr(header+1, headerClose, true)
	refs := w.refs(header+1, headerClose)
	if len(refs) > 0 {
		w.addRows(w.toks[header].line, refs, SinkBoundedLoopAlloc, "for")
		if name := w.loopVariable(header+1, headerClose); name != "" {
			w.taint[name] = refs[0].info
		}
	}
	from, bodyTo, after, ok := w.blockAt(headerClose+1, to)
	if !ok {
		return i, false
	}
	w.walk(from, bodyTo, true)
	return after, true
}

func (w *jsWalker) walkWhile(i, to int, inLoop bool) (int, bool) {
	if i+1 >= to || !w.toks[i+1].is("(") {
		return i, false
	}
	condOpen := i + 1
	condClose := matchingClose(w.toks, condOpen)
	if condClose < 0 {
		return i, false
	}
	w.scanExpr(condOpen+1, condClose, inLoop)
	if refs := w.refs(condOpen+1, condClose); len(refs) > 0 {
		w.addRows(w.toks[condOpen].line, refs, SinkBoundedLoopAlloc, "while")
	}
	from, bodyTo, after, ok := w.blockAt(condClose+1, to)
	if !ok {
		return i, false
	}
	w.walk(from, bodyTo, true)
	return after, true
}

// walkDo reads a do-while body as a loop and steps past the trailing condition.
func (w *jsWalker) walkDo(i, to int) (int, bool) {
	from, bodyTo, after, ok := w.blockAt(i+1, to)
	if !ok {
		return i, false
	}
	w.walk(from, bodyTo, true)
	next := after
	if next < to && w.toks[next].word("while") && next+1 < to && w.toks[next+1].is("(") {
		condClose := matchingClose(w.toks, next+1)
		if condClose < 0 {
			return i, false
		}
		w.scanExpr(next+2, condClose, true)
		if refs := w.refs(next+2, condClose); len(refs) > 0 {
			w.addRows(w.toks[next+1].line, refs, SinkBoundedLoopAlloc, "do-while")
		}
		next = condClose + 1
	}
	return next, true
}

// walkBody reads the brace block that follows a header keyword, such as a switch.
func (w *jsWalker) walkBody(i, to int, inLoop bool) (int, bool) {
	j := i + 1
	for j < to && !w.toks[j].is("{") && !w.toks[j].is(";") {
		j++
	}
	if j >= to || !w.toks[j].is("{") {
		return i, false
	}
	end := matchingClose(w.toks, j)
	if end < 0 {
		return i, false
	}
	w.walk(j+1, end, inLoop)
	return end + 1, true
}

func (w *jsWalker) walkTry(i, to int, inLoop bool) (int, bool) {
	next, ok := w.walkBody(i, to, inLoop)
	if !ok {
		return i, false
	}
	for next < to && (w.toks[next].word("catch") || w.toks[next].word("finally")) {
		start := next + 1
		if start < to && w.toks[start].is("(") {
			closeIdx := matchingClose(w.toks, start)
			if closeIdx < 0 {
				break
			}
			start = closeIdx + 1
		}
		if start >= to || !w.toks[start].is("{") {
			break
		}
		end := matchingClose(w.toks, start)
		if end < 0 {
			break
		}
		w.walk(start+1, end, inLoop)
		next = end + 1
	}
	return next, true
}

func (w *jsWalker) skipClass(i, to int) int {
	for j := i + 1; j < to; j++ {
		if w.toks[j].is("{") {
			if end := matchingClose(w.toks, j); end >= 0 {
				return end + 1
			}
			return to
		}
		if w.toks[j].is(";") {
			return j
		}
	}
	return to
}

func (w *jsWalker) walkDecl(i, to int, inLoop bool) (int, bool) {
	j := i + 1
	if j >= to || w.toks[j].kind != tokIdent {
		return i, false
	}
	name := w.toks[j].text
	j++
	if j < to && w.toks[j].is(":") {
		for j < to && !w.toks[j].is("=") && !w.toks[j].is(";") {
			j++
		}
	}
	if j >= to || !isJSAssign(w.toks[j].text) {
		return i, false
	}
	op := w.toks[j].text
	from := j + 1
	end := stmtEnd(w.toks, from, to)
	w.assign(name, op, w.toks[j].line, from, end, inLoop)
	return end, true
}

func (w *jsWalker) walkAssign(i, to int, inLoop bool) (int, bool) {
	chain, next := chainAt(w.toks, i)
	if len(chain) == 0 || next >= to || !isJSAssign(w.toks[next].text) {
		return i, false
	}
	op := w.toks[next].text
	from := next + 1
	end := stmtEnd(w.toks, from, to)
	if len(chain) > 1 {
		if kind, ok := jsMemberSink(chain); ok {
			w.addRows(w.toks[i].line, w.refs(from, end), kind, strings.Join(chain, "."))
		} else {
			w.scanExpr(from, end, inLoop)
		}
		return end, true
	}
	w.assign(chain[0], op, w.toks[next].line, from, end, inLoop)
	return end, true
}

func (w *jsWalker) assign(name, op string, line, from, to int, inLoop bool) {
	w.scanExpr(from, to, inLoop)
	refs := w.refs(from, to)
	if isJSCompound(op) && len(refs) > 0 {
		w.addRows(line, refs, SinkArithmetic, op)
	}
	delete(w.guards, name)
	if len(refs) == 0 {
		delete(w.taint, name)
		return
	}
	w.taint[name] = refs[0].info
	if guard := w.sanitizer(from, to); guard != "" {
		w.recordGuard(name, line, 0, guard)
		return
	}
	if guard := w.allGuarded(line, refs); guard != "" {
		w.recordGuard(name, line, 0, guard)
	}
}

func (w *jsWalker) scanExpr(from, to int, inLoop bool) {
	for i := from; i < to; i++ {
		if end, ok := w.childEnd(i); ok {
			i = end - 1
			continue
		}
		t := w.toks[i]
		if t.kind == tokPunct {
			switch t.text {
			case "+", "-", "*":
				if inLoop {
					if refs := w.refs(from, to); len(refs) > 0 {
						w.addRows(t.line, refs, SinkArithmetic, t.text)
					}
				}
			case "/", "%":
				if refs := w.refs(i+1, w.divisorEnd(i+1, to)); len(refs) > 0 {
					w.addRows(t.line, refs, SinkArithmetic, t.text)
				}
			}
			continue
		}
		if t.kind != tokIdent {
			continue
		}
		chain, next := chainAt(w.toks, i)
		if next < to && w.toks[next].is("(") {
			w.checkCall(i, chain, next, to)
		}
		if len(chain) > 1 {
			// A dotted chain is one expression; reading each segment again would report it twice.
			i = next - 1
		}
	}
}

// divisorEnd returns the end of the operand that follows a division or modulo operator.
func (w *jsWalker) divisorEnd(from, to int) int {
	depth := 0
	for i := from; i < to; i++ {
		t := w.toks[i]
		if t.kind != tokPunct {
			continue
		}
		switch t.text {
		case "(", "[", "{", interpOpen:
			depth++
		case ")", "]", "}", interpClose:
			if depth == 0 {
				return i
			}
			depth--
		case ",", ";", "+", "-", "*", "/", "%", "&&", "||", "??", "==", "===", "!=", "!==",
			">", "<", ">=", "<=", "?", ":":
			if depth == 0 {
				return i
			}
		}
	}
	return to
}

func (w *jsWalker) checkCall(start int, chain []string, open, to int) {
	closeIdx := matchingClose(w.toks, open)
	if closeIdx < 0 || closeIdx >= to {
		return
	}
	spec, ok := jsSink(chain, w.resWriters)
	if !ok {
		return
	}
	sink := strings.Join(chain, ".")
	line := w.toks[start].line
	if spec.receiver {
		w.addRows(line, w.refs(start, open), spec.kind, sink)
	}
	for _, span := range w.argumentSpans(open, closeIdx, spec.args) {
		w.addRows(line, w.refs(span[0], span[1]), spec.kind, sink)
	}
}

// argumentSpans returns the token span of each argument the sink cares about.
func (w *jsWalker) argumentSpans(open, closeIdx int, want []int) [][2]int {
	var spans [][2]int
	start := open + 1
	depth := 0
	index := 0
	for i := open + 1; i <= closeIdx; i++ {
		if i == closeIdx || (depth == 0 && w.toks[i].is(",")) {
			if want == nil || containsIndex(want, index) {
				spans = append(spans, [2]int{start, i})
			}
			index++
			start = i + 1
			continue
		}
		if w.toks[i].kind == tokPunct {
			switch w.toks[i].text {
			case "(", "[", "{", interpOpen:
				depth++
			case ")", "]", "}", interpClose:
				depth--
			}
		}
	}
	return spans
}

func containsIndex(list []int, want int) bool {
	for _, n := range list {
		if n == want {
			return true
		}
	}
	return false
}

// refs returns every tainted variable and inline source an expression mentions.
func (w *jsWalker) refs(from, to int) []taintedRef {
	var out []taintedRef
	seen := map[string]bool{}
	for i := from; i < to; i++ {
		if end, ok := w.childEnd(i); ok {
			i = end - 1
			continue
		}
		t := w.toks[i]
		if t.kind != tokIdent {
			continue
		}
		chain, next := chainAt(w.toks, i)
		if len(chain) > 1 {
			if root, origin, ok := jsSourceChain(chain, w.httpVars); ok {
				key := origin + "|" + root
				if !seen[key] {
					seen[key] = true
					out = append(out, taintedRef{info: taintInfo{root: root, origin: origin}})
				}
				i = next - 1
				continue
			}
		}
		if ti, ok := w.taint[t.text]; ok {
			key := "var|" + t.text
			if !seen[key] {
				seen[key] = true
				out = append(out, taintedRef{varName: t.text, info: ti})
			}
		}
	}
	return out
}

func (w *jsWalker) addRows(line int, refs []taintedRef, kind, sink string) {
	for _, ref := range refs {
		w.addRow(line, ref, kind, sink)
	}
}

func (w *jsWalker) addRow(line int, ref taintedRef, kind, sink string) {
	guard := ""
	if ref.varName != "" {
		guard = guardAt(w.guards, line, ref.varName)
	}
	key := fmt.Sprintf("%d:%s:%s:%s:%s:%s:%t", line, w.name, ref.varName, ref.info.root, kind, sink, guard != "")
	if w.seen[key] {
		return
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

func (w *jsWalker) recordGuard(name string, start, end int, desc string) {
	if name == "" {
		return
	}
	w.guards[name] = append(w.guards[name], lineGuard{start: start, end: end, desc: desc})
}

func (w *jsWalker) allGuarded(line int, refs []taintedRef) string {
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

// sanitizer reports the sanitizing call an expression is made of, or "".
func (w *jsWalker) sanitizer(from, to int) string {
	if from >= to {
		return ""
	}
	chain, next := chainAt(w.toks, from)
	if len(chain) == 0 || next >= to || !w.toks[next].is("(") {
		return ""
	}
	if closeIdx := matchingClose(w.toks, next); closeIdx != to-1 {
		return ""
	}
	return jsSanitizer(chain)
}

// containment reports whether a condition narrows a value to an allowed prefix, suffix or set.
func (w *jsWalker) containment(from, to int) bool {
	for i := from; i < to; i++ {
		if w.toks[i].kind != tokIdent {
			continue
		}
		switch w.toks[i].text {
		case "startsWith", "endsWith", "includes", "indexOf", "lastIndexOf", "match", "test",
			"hasOwnProperty", "in":
			return true
		}
	}
	return false
}

// exits reports whether a block always leaves the function or the loop it sits in.
func (w *jsWalker) exits(from, to int) bool {
	start := w.lastStatementStart(from, to)
	if start < from || start >= to {
		return false
	}
	switch w.toks[start].text {
	case "return", "throw", "continue", "break":
		return true
	}
	return false
}

func (w *jsWalker) lastStatementStart(from, to int) int {
	depth := 0
	last := from
	for i := from; i < to; i++ {
		t := w.toks[i]
		if t.kind != tokPunct {
			continue
		}
		ended := 0
		switch t.text {
		case "(", "[", "{", interpOpen:
			depth++
		case ")", "]", "}":
			depth--
			ended = i + 1
		case interpClose:
			// A hole closes an expression, never a statement: the template it sits in continues, so
			// `return `${f(x)}`` is still one statement that starts at `return`.
			depth--
		case ";":
			ended = i + 1
		}
		if ended > 0 && depth == 0 {
			for ended < to && w.toks[ended].is(";") {
				ended++
			}
			if ended < to {
				last = ended
			}
		}
	}
	return last
}

// loopVariable names the variable a for-statement binds: `for (const item of list)`.
func (w *jsWalker) loopVariable(from, to int) string {
	for i := from; i < to; i++ {
		if w.toks[i].word("const") || w.toks[i].word("let") || w.toks[i].word("var") {
			if i+1 < to && w.toks[i+1].kind == tokIdent {
				return w.toks[i+1].text
			}
			return ""
		}
	}
	return ""
}

func varNamesOf(refs []taintedRef) []string {
	var names []string
	for _, ref := range refs {
		if ref.varName != "" {
			names = append(names, ref.varName)
		}
	}
	return names
}

// jsHTTPSource names the parameters a request arrives through.
func jsHTTPSource(name string) bool {
	switch name {
	case "req", "request", "ctx":
		return true
	}
	return false
}

// jsResponseWriter names the parameters that write a response body.
func jsResponseWriter(name string) bool {
	switch name {
	case "res", "response", "reply":
		return true
	}
	return false
}

func isJSAssign(op string) bool {
	switch op {
	case "=", "+=", "-=", "*=", "/=", "%=", "**=", "||=", "&&=", "??=":
		return true
	}
	return false
}

func isJSCompound(op string) bool {
	switch op {
	case "+=", "-=", "*=", "/=", "%=", "**=":
		return true
	}
	return false
}

// jsSourceChain names the input a property chain reads from, when it reads one.
func jsSourceChain(chain []string, httpVars map[string]bool) (root, origin string, ok bool) {
	head := chain[0]
	switch head {
	case "process":
		if len(chain) >= 2 && chain[1] == "env" {
			if len(chain) >= 3 {
				return "process.env." + chain[2], "env", true
			}
			return "process.env", "env", true
		}
		if len(chain) >= 2 && chain[1] == "argv" {
			return "process.argv", "cli", true
		}
	case "Deno":
		if len(chain) >= 2 && chain[1] == "env" {
			if len(chain) >= 4 {
				return "Deno.env." + chain[3], "env", true
			}
			return "Deno.env", "env", true
		}
		if len(chain) >= 2 && chain[1] == "args" {
			return "Deno.args", "cli", true
		}
	}
	if httpVars[head] && len(chain) >= 2 {
		switch chain[1] {
		case "query", "body", "params", "headers", "files", "cookies", "form", "file":
			if len(chain) >= 3 {
				return head + "." + chain[1] + "." + chain[2], "http", true
			}
			return head + "." + chain[1], "http", true
		}
	}
	if head == "location" && len(chain) >= 2 {
		return "location." + chain[1], "http", true
	}
	if head == "document" && len(chain) >= 3 && chain[1] == "location" {
		return "document.location." + chain[2], "http", true
	}
	return "", "", false
}

// jsSinkSpec is how one sink call is read: its kind, the arguments that carry the value, and whether
// the object the method hangs off carries it too.
type jsSinkSpec struct {
	kind     string
	args     []int
	receiver bool
}

var (
	jsExecNames    = map[string]bool{"exec": true, "execSync": true, "execFile": true, "execFileSync": true, "spawn": true, "spawnSync": true, "fork": true, "system": true, "popen": true, "eval": true}
	jsSQLNames     = map[string]bool{"query": true, "querySync": true, "execute": true, "executeSync": true, "raw": true, "$queryRaw": true, "$executeRaw": true, "$queryRawUnsafe": true, "$executeRawUnsafe": true}
	jsFSObjects    = map[string]bool{"fs": true, "fsp": true, "fsPromises": true, "promises": true, "fse": true}
	jsRegexMethods = map[string]bool{"match": true, "matchAll": true, "search": true, "replace": true, "replaceAll": true}
	jsCaseMethods  = map[string]bool{"toLowerCase": true, "toUpperCase": true, "toLocaleLowerCase": true, "toLocaleUpperCase": true, "localeCompare": true, "normalize": true}
	jsZoneMethods  = map[string]bool{"toLocaleString": true, "toLocaleDateString": true, "toLocaleTimeString": true}
	jsMarkupFields = map[string]bool{"innerHTML": true, "outerHTML": true, "srcdoc": true}
	jsFilesystem   = map[string]bool{
		"readFile": true, "readFileSync": true, "writeFile": true, "writeFileSync": true,
		"appendFile": true, "appendFileSync": true, "createReadStream": true, "createWriteStream": true,
		"sendFile": true, "readdirSync": true, "mkdirSync": true, "mkdtempSync": true,
		"copyFile": true, "copyFileSync": true, "unlinkSync": true, "rmSync": true,
		"statSync": true, "lstatSync": true, "openSync": true, "truncateSync": true,
		"readdir": true, "mkdir": true, "mkdtemp": true, "open": true, "stat": true, "lstat": true,
		"unlink": true, "rm": true, "access": true, "chmod": true, "truncate": true,
		"rename": true, "renameSync": true,
	}
	// jsAmbiguousFS are names a framework also uses; they only count on a filesystem object.
	jsAmbiguousFS = map[string]bool{
		"open": true, "stat": true, "lstat": true, "rm": true, "unlink": true, "mkdir": true,
		"readdir": true, "access": true, "chmod": true, "truncate": true, "rename": true, "sendFile": true,
	}
)

// jsSink reads a call chain as a sensitive sink, or reports that it is not one.
func jsSink(chain []string, resWriters map[string]bool) (jsSinkSpec, bool) {
	if len(chain) == 0 {
		return jsSinkSpec{}, false
	}
	last := chain[len(chain)-1]
	obj := ""
	if len(chain) > 1 {
		obj = chain[len(chain)-2]
	}
	full := strings.Join(chain, ".")

	if resWriters[chain[0]] {
		switch last {
		case "send", "write", "end", "render":
			return jsSinkSpec{kind: SinkTemplateHTML}, true
		case "sendFile", "download":
			return jsSinkSpec{kind: SinkFilesystemPath}, true
		}
	}
	switch {
	case jsExecNames[last], full == "vm.runInNewContext", full == "vm.runInThisContext", chain[0] == "Function":
		return jsSinkSpec{kind: SinkExec}, true
	case jsFilesystem[last] && (!jsAmbiguousFS[last] || jsFSObjects[obj]):
		return jsSinkSpec{kind: SinkFilesystemPath}, true
	case jsSQLNames[last]:
		return jsSinkSpec{kind: SinkSQL, args: []int{0}}, true
	case last == "fetch", last == "urlopen":
		return jsSinkSpec{kind: SinkNetworkURL}, true
	case obj == "axios" || obj == "http" || obj == "https" || obj == "got" || obj == "needle" || obj == "superagent":
		return jsSinkSpec{kind: SinkNetworkURL}, true
	case chain[0] == "URL":
		return jsSinkSpec{kind: SinkNetworkURL, args: []int{0}}, true
	case obj == "url" && (last == "parse" || last == "resolve"):
		return jsSinkSpec{kind: SinkNetworkURL, args: []int{0}}, true
	case obj == "document" && (last == "write" || last == "writeln"):
		return jsSinkSpec{kind: SinkTemplateHTML}, true
	case last == "insertAdjacentHTML":
		return jsSinkSpec{kind: SinkTemplateHTML, args: []int{1}}, true
	case obj == "JSON" && last == "parse":
		return jsSinkSpec{kind: SinkDeserialization, args: []int{0}}, true
	case (obj == "yaml" || obj == "jsyaml") && (last == "load" || last == "loadAll"):
		return jsSinkSpec{kind: SinkDeserialization}, true
	case last == "unserialize" || last == "deserialize":
		return jsSinkSpec{kind: SinkDeserialization}, true
	case chain[0] == "RegExp":
		return jsSinkSpec{kind: SinkRegex, args: []int{0}}, true
	case jsRegexMethods[last]:
		return jsSinkSpec{kind: SinkRegex, args: []int{0}}, true
	case last == "test":
		return jsSinkSpec{kind: SinkRegex, receiver: true}, true
	case jsCaseMethods[last]:
		return jsSinkSpec{kind: SinkCaseLocale, receiver: true}, true
	case jsZoneMethods[last]:
		return jsSinkSpec{kind: SinkTimezone, receiver: true}, true
	case last == "DateTimeFormat" || (obj == "moment" && last == "tz"):
		return jsSinkSpec{kind: SinkTimezone}, true
	case chain[0] == "Array" || (obj == "Array" && last == "from"):
		return jsSinkSpec{kind: SinkBoundedLoopAlloc}, true
	case obj == "Buffer" && (last == "alloc" || last == "allocUnsafe"):
		return jsSinkSpec{kind: SinkBoundedLoopAlloc, args: []int{0}}, true
	case last == "repeat":
		return jsSinkSpec{kind: SinkBoundedLoopAlloc, receiver: true}, true
	}
	return jsSinkSpec{}, false
}

// jsMemberSink reads an assignment to a property that renders markup straight into a document.
func jsMemberSink(chain []string) (string, bool) {
	if jsMarkupFields[chain[len(chain)-1]] {
		return SinkTemplateHTML, true
	}
	return "", false
}

// jsSanitizer reports the sanitizing call a chain names, or "".
func jsSanitizer(chain []string) string {
	if len(chain) == 0 {
		return ""
	}
	last := chain[len(chain)-1]
	switch last {
	case "basename", "escapeHtml", "escapeHTML", "escape", "encodeURIComponent", "encodeURI",
		"parseInt", "parseFloat", "Number", "quote", "sanitizeHtml", "clean", "purify":
		return strings.Join(chain, ".")
	}
	if isValidatorName(last) {
		return strings.Join(chain, ".")
	}
	return ""
}
