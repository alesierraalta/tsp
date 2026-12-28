package surface

import (
	"sort"
	"strings"
)

// noteJSTokenizer names what the JavaScript/TypeScript half of the probe cannot see.
const noteJSTokenizer = "javascript/typescript rows come from a tokenizer, not a parser: comments, strings and regex literals are skipped and template interpolations are read, but JSX, decorators, prototype patching, property/object aliasing, class field initializers, computed class member keys and taint crossing a function boundary are not tracked (heuristic)"

// jsLexer reads JavaScript and TypeScript tokens, dropping the text that must never count as code.
type jsLexer struct {
	src    string
	pos    int
	line   int
	fail   string
	toks   []srcTok
	record bool
	spans  []JSSpan
	interp int
	// parens holds, per open paren, whether it opens the head of a control statement.
	parens     []bool
	headClosed bool
}

// JSSpan is a half-open byte range [Start, End) of source text that is not code.
type JSSpan struct {
	Start int
	End   int
}

// lexJS tokenizes a file; a non-empty reason names the string, template or comment that never closes.
func lexJS(src []byte) ([]srcTok, string) {
	l := &jsLexer{src: string(src), line: 1}
	if !l.lex(false) {
		return nil, l.fail
	}
	return l.toks, ""
}

// JSSkipSpans lexes src like lexJS and returns the byte ranges of the text it drops: quoted
// strings, template literals, line and block comments and regular expression literals. The ranges
// are sorted, disjoint and in source order. Unlike lexJS it never fails: an unterminated construct
// is skipped to the end of the input, so a caller scanning raw offsets always makes progress.
func JSSkipSpans(src string) []JSSpan {
	l := &jsLexer{src: src, line: 1, record: true}
	l.lex(false)
	return l.spans
}

// mark records the skipped range [start, end) when recording is on and the lexer is not reading a
// template interpolation, whose text the enclosing template span already covers.
func (l *jsLexer) mark(start, end int) {
	if !l.record || l.interp > 0 {
		return
	}
	if end > len(l.src) {
		end = len(l.src)
	}
	l.spans = append(l.spans, JSSpan{start, end})
}

func (l *jsLexer) push(kind srcTokKind, text string, line int) {
	l.toks = append(l.toks, srcTok{kind: kind, text: text, line: line})
}

func (l *jsLexer) at(offset int) byte {
	if l.pos+offset >= len(l.src) {
		return 0
	}
	return l.src[l.pos+offset]
}

// lex reads tokens until the end of input, or until the brace that closes a template interpolation.
func (l *jsLexer) lex(inInterpolation bool) bool {
	depth := 0
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		switch {
		case c == '\n':
			l.line++
			l.pos++
		case c == ' ' || c == '\t' || c == '\r' || c == '\f' || c == '\v':
			l.pos++
		case c == '#' && l.pos == 0 && l.at(1) == '!':
			l.skipLine()
		case c == '/' && l.at(1) == '/':
			start := l.pos
			l.skipLine()
			l.mark(start, l.pos)
		case c == '/' && l.at(1) == '*':
			start := l.pos
			if !l.skipBlockComment() {
				l.mark(start, len(l.src))
				return false
			}
			l.mark(start, l.pos)
		case c == '\'' || c == '"':
			start := l.pos
			if !l.lexQuoted() {
				l.mark(start, len(l.src))
				return false
			}
			l.mark(start, l.pos)
		case c == '`':
			start := l.pos
			if !l.lexTemplate() {
				l.mark(start, len(l.src))
				return false
			}
			l.mark(start, l.pos)
		case c == '/' && l.regexAllowed():
			start := l.pos
			if !l.lexRegex() {
				l.mark(start, len(l.src))
				return false
			}
			l.mark(start, l.pos)
		case isIdentStart(c):
			start := l.pos
			for l.pos < len(l.src) && isIdentPart(l.src[l.pos]) {
				l.pos++
			}
			l.push(tokIdent, l.src[start:l.pos], l.line)
		case c >= '0' && c <= '9':
			start := l.pos
			for l.pos < len(l.src) && (isIdentPart(l.src[l.pos]) || l.src[l.pos] == '.') {
				l.pos++
			}
			l.push(tokNumber, l.src[start:l.pos], l.line)
		case inInterpolation && c == '}' && depth == 0:
			return true
		case c == '(':
			l.parens = append(l.parens, l.opensControlHead())
			l.push(tokPunct, "(", l.line)
			l.pos++
		case c == ')':
			l.headClosed = false
			if n := len(l.parens); n > 0 {
				l.headClosed, l.parens = l.parens[n-1], l.parens[:n-1]
			}
			l.push(tokPunct, ")", l.line)
			l.pos++
		case c == '{':
			depth++
			l.push(tokPunct, "{", l.line)
			l.pos++
		case c == '}':
			depth--
			l.push(tokPunct, "}", l.line)
			l.pos++
		default:
			op := l.punct()
			l.push(tokPunct, op, l.line)
			l.pos += len(op)
		}
	}
	return !inInterpolation
}

// jsOperators are the multi-character operators, longest first.
var jsOperators = []string{
	"...", "===", "!==", "**=", "<<=", ">>=", "=>", "==", "!=", "<=", ">=", "&&", "||",
	"??", "?.", "+=", "-=", "*=", "/=", "%=", "++", "--", "**", "<<", ">>", "|=", "&=", "^=",
}

func (l *jsLexer) punct() string {
	rest := l.src[l.pos:]
	for _, op := range jsOperators {
		if strings.HasPrefix(rest, op) {
			return op
		}
	}
	return rest[:1]
}

func (l *jsLexer) skipLine() {
	for l.pos < len(l.src) && l.src[l.pos] != '\n' {
		l.pos++
	}
}

func (l *jsLexer) skipBlockComment() bool {
	l.pos += 2
	for l.pos < len(l.src) {
		switch {
		case l.src[l.pos] == '\n':
			l.line++
			l.pos++
		case l.src[l.pos] == '*' && l.at(1) == '/':
			l.pos += 2
			return true
		default:
			l.pos++
		}
	}
	l.fail = "unterminated block comment"
	return false
}

func (l *jsLexer) lexQuoted() bool {
	quote := l.src[l.pos]
	line := l.line
	l.pos++
	for l.pos < len(l.src) {
		switch c := l.src[l.pos]; {
		case c == '\\':
			l.pos += 2
		case c == quote:
			l.pos++
			l.push(tokString, "", line)
			return true
		case c == '\n':
			l.fail = "unterminated string"
			return false
		default:
			l.pos++
		}
	}
	l.fail = "unterminated string"
	return false
}

// lexTemplate reads a template literal, lexing ${...} interpolations as ordinary tokens bracketed by
// interpOpen and interpClose: an interpolation holds code, so a comma inside it must not read as the
// end of an enclosing arrow body, while its braces must not read as a block or an object literal.
func (l *jsLexer) lexTemplate() bool {
	line := l.line
	l.pos++
	for l.pos < len(l.src) {
		switch c := l.src[l.pos]; {
		case c == '\\':
			l.pos += 2
		case c == '\n':
			l.line++
			l.pos++
		case c == '`':
			l.pos++
			l.push(tokString, "", line)
			return true
		case c == '$' && l.at(1) == '{':
			if !l.lexInterpolation() {
				return false
			}
		default:
			l.pos++
		}
	}
	l.fail = "unterminated template literal"
	return false
}

// lexInterpolation reads one ${...} hole of a template literal as ordinary tokens bracketed by
// interpOpen and interpClose, so a comma inside the hole never ends an enclosing expression and the
// hole's braces never read as a block. It returns false when the hole never closes.
func (l *jsLexer) lexInterpolation() bool {
	l.pos += 2
	l.push(tokPunct, interpOpen, l.line)
	l.interp++
	if !l.lex(true) {
		l.interp--
		if l.fail == "" {
			l.fail = "unterminated template interpolation"
		}
		return false
	}
	l.interp--
	if l.pos < len(l.src) && l.src[l.pos] == '}' {
		l.push(tokPunct, interpClose, l.line)
		l.pos++
	}
	return true
}

func (l *jsLexer) lexRegex() bool {
	line := l.line
	l.pos++
	inClass := false
	for l.pos < len(l.src) {
		switch c := l.src[l.pos]; {
		case c == '\\':
			l.pos += 2
		case c == '\n':
			l.fail = "unterminated regular expression"
			return false
		case c == '[':
			inClass = true
			l.pos++
		case c == ']':
			inClass = false
			l.pos++
		case c == '/' && !inClass:
			l.pos++
			for l.pos < len(l.src) && isIdentPart(l.src[l.pos]) {
				l.pos++
			}
			l.push(tokString, "", line)
			return true
		default:
			l.pos++
		}
	}
	l.fail = "unterminated regular expression"
	return false
}

// regexAllowed decides whether a slash opens a regex literal or divides, from the previous token.
func (l *jsLexer) regexAllowed() bool {
	if len(l.toks) == 0 {
		return true
	}
	last := l.toks[len(l.toks)-1]
	switch last.kind {
	case tokIdent:
		switch last.text {
		case "return", "typeof", "case", "in", "of", "new", "delete", "void", "do", "else",
			"yield", "await", "instanceof", "throw":
			return true
		}
		return false
	case tokPunct:
		switch last.text {
		case ")":
			return l.headClosed
		case "]", "}", "++", "--":
			return false
		}
		return true
	}
	return false
}

// opensControlHead reports whether the next paren follows a control keyword that is not a property name.
func (l *jsLexer) opensControlHead() bool {
	i := len(l.toks) - 1
	if i >= 0 && l.toks[i].text == "await" {
		i--
		return i >= 0 && l.toks[i].text == "for"
	}
	if i < 0 || l.toks[i].kind != tokIdent {
		return false
	}
	switch l.toks[i].text {
	case "if", "for", "while", "switch", "catch", "with":
		return i == 0 || (l.toks[i-1].text != "." && l.toks[i-1].text != "?." && l.toks[i-1].text != "#")
	}
	return false
}

// jsFunc is one function a change touches: its name, parameters and the token span of its body.
type jsFunc struct {
	name   string
	params []string
	from   int
	to     int
	method bool
}

// jsReserved are the words that introduce a statement rather than name a function.
var jsReserved = map[string]bool{
	"if": true, "for": true, "while": true, "switch": true, "catch": true, "return": true,
	"function": true, "typeof": true, "await": true, "new": true, "do": true, "else": true,
	"in": true, "of": true, "case": true, "with": true, "yield": true, "delete": true,
	"void": true, "instanceof": true, "super": true, "this": true, "try": true, "finally": true,
	"throw": true, "const": true, "let": true, "var": true, "class": true, "import": true,
	"export": true, "default": true, "extends": true, "static": true, "get": true, "set": true,
	"async": true,
}

// jsFunctions finds every function literal, declaration and method in a file, nested ones included.
func jsFunctions(toks []srcTok) []jsFunc {
	var out []jsFunc
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		switch {
		case t.word("function"):
			if f, ok := jsFunctionDecl(toks, i); ok {
				out = append(out, f)
			}
		case t.is("=>"):
			if f, ok := jsArrow(toks, i); ok {
				out = append(out, f)
			}
		case t.kind == tokIdent && !jsReserved[t.text] && jsMethodStart(toks, i):
			if f, ok := jsMethod(toks, i); ok {
				out = append(out, f)
			}
		}
	}
	// A parameter default can hold an arrow that is discovered before the declaration around it, so the
	// order jsNestedFuncs searches in is set here rather than assumed from the walk.
	sort.Slice(out, func(a, b int) bool { return out[a].from < out[b].from })
	return out
}

func jsFunctionDecl(toks []srcTok, i int) (jsFunc, bool) {
	j := i + 1
	if j < len(toks) && toks[j].is("*") {
		j++
	}
	name := ""
	if j < len(toks) && toks[j].kind == tokIdent {
		name = toks[j].text
		j++
	}
	if name == "" {
		name = jsAssignedName(toks, i)
	}
	j = jsSkipTypeParams(toks, j)
	if j >= len(toks) || !toks[j].is("(") {
		return jsFunc{}, false
	}
	closeIdx := matchingClose(toks, j)
	if closeIdx < 0 {
		return jsFunc{}, false
	}
	params := jsParamNames(toks, j, closeIdx)
	k := jsSkipReturnType(toks, closeIdx+1)
	if k >= len(toks) || !toks[k].is("{") {
		return jsFunc{}, false
	}
	end := matchingClose(toks, k)
	if end < 0 {
		return jsFunc{}, false
	}
	return jsFunc{name: jsNameOrAnonymous(name), params: params, from: k + 1, to: end}, true
}

func jsArrow(toks []srcTok, i int) (jsFunc, bool) {
	var params []string
	var before int
	if p := jsArrowParamListEnd(toks, i); p >= 0 {
		open := matchingOpen(toks, p)
		if open < 0 {
			return jsFunc{}, false
		}
		params = jsParamNames(toks, open, p)
		before = open
		if g, ok := jsGenericParamStart(toks, open-1); ok {
			before = g
		}
	} else if name, ok := jsShorthandParam(toks, i); ok {
		params = []string{name}
		before = i - 1
	} else {
		return jsFunc{}, false
	}
	name := jsNameOrAnonymous(jsAssignedName(toks, before))
	body := i + 1
	// A template-led body starts with interpOpen, never with "{", so it is read as a concise body.
	if body < len(toks) && toks[body].is("{") {
		end := matchingClose(toks, body)
		if end < 0 {
			return jsFunc{}, false
		}
		return jsFunc{name: name, params: params, from: body + 1, to: end}, true
	}
	if body >= len(toks) {
		return jsFunc{}, false
	}
	return jsFunc{name: name, params: params, from: body, to: arrowBodyEnd(toks, body, len(toks))}, true
}

// jsArrowParamListEnd returns the index of the `)` closing the parameter list the arrow at i binds, or
// -1 when the arrow binds a bare identifier. TypeScript writes the return type between the two —
// `(req: Req): void =>`, `(): (() => void) =>` — so the boundary is decided from the `:` that follows a
// parameter list, never from the token before `=>`: a group after that colon is a return type, and a
// group before a ternary's colon is not a parameter list.
func jsArrowParamListEnd(toks []srcTok, i int) int {
	if i <= 0 {
		return -1
	}
	p := i - 1
	if close, ok := jsReturnTypeParams(toks, p); ok {
		return close
	}
	if toks[p].is(")") {
		return p
	}
	return -1
}

// jsReturnTypeParams walks back from the last token of an arrow's return type to the `:` that separates
// it from the parameter list, and returns that list's `)`. The walk stops at a statement, argument or
// element boundary — `,`, `;`, `=>`, `=`, `?` and an unmatched bracket — so a flat list of arrows stays
// linear instead of rescanning every arrow before it. A `${...}` hole in the type is one group, so the
// `:` of a conditional inside it is never the separator.
func jsReturnTypeParams(toks []srcTok, p int) (int, bool) {
	depth := 0
	for j := p; j >= 0; j-- {
		t := toks[j]
		if t.kind != tokPunct {
			continue
		}
		switch t.text {
		case ")", "]", "}", ">", interpClose:
			depth++
		case "(", "[", "{", "<", interpOpen:
			if depth == 0 {
				return 0, false
			}
			depth--
		case ":":
			if depth == 0 {
				return jsParamListBeforeColon(toks, j)
			}
		case ",", ";", "=>", "=", "?":
			if depth == 0 {
				return 0, false
			}
		}
	}
	return 0, false
}

// jsParamListBeforeColon returns the `)` closing the parameter list that ends before the colon at c,
// when that list sits where an arrow's parameters sit: after `=`, `(`, `[`, `,`, `=>`, `default`,
// `export`, `async`, `return`, `yield`, `await`, an object key's `:` or the start of a statement, and
// after a generic parameter list in any of those positions. A ternary's `:` followed by a group is not
// one, so `flag ? (a) : p =>` keeps p as its shorthand parameter.
func jsParamListBeforeColon(toks []srcTok, c int) (int, bool) {
	closeIdx := c - 1
	if closeIdx < 0 || !toks[closeIdx].is(")") {
		return 0, false
	}
	open := matchingOpen(toks, closeIdx)
	if open < 0 || !jsArrowParamStart(toks, open) {
		return 0, false
	}
	return closeIdx, true
}

// jsArrowParamStart reports whether the token before the `(` at open puts a parameter list where an
// arrow's parameters sit. `<T>(x: T) =>` and `export default (x) =>` both start one, so a generic
// parameter list is stepped over and the keywords that introduce an expression are accepted.
func jsArrowParamStart(toks []srcTok, open int) bool {
	if open == 0 {
		return true
	}
	j := open - 1
	if toks[j].is(">") {
		g, ok := jsGenericParamStart(toks, j)
		if !ok || g == 0 {
			return false
		}
		j = g - 1
	}
	prev := toks[j]
	switch {
	case prev.is("=") || prev.is("(") || prev.is("[") || prev.is(",") || prev.is(":") ||
		prev.is(";") || prev.is("{") || prev.is("}") || prev.is("=>"):
		return true
	case prev.kind == tokIdent && (prev.text == "async" || prev.text == "return" ||
		prev.text == "default" || prev.text == "export" || prev.text == "yield" || prev.text == "await"):
		return true
	}
	return false
}

// jsGenericParamStart returns the index of the `<` that opens the generic parameter list closed by the
// `>` at end, or false when the brackets do not pair. The walk stops at a statement or assignment
// boundary, so a comparison is never read as a generic list.
func jsGenericParamStart(toks []srcTok, end int) (int, bool) {
	if end < 0 || !toks[end].is(">") {
		return 0, false
	}
	depth := 0
	for j := end; j >= 0; j-- {
		switch {
		case toks[j].is(">"):
			depth++
		case toks[j].is("<"):
			depth--
			if depth == 0 {
				return j, true
			}
		case toks[j].is(";") || toks[j].is("=") || toks[j].is("{") || toks[j].is("}"):
			return 0, false
		}
	}
	return 0, false
}

// jsShorthandParam returns the identifier an arrow binds without a parameter list, `x => x`. An
// identifier that sits after the colon of a return type is an annotation, never a parameter.
func jsShorthandParam(toks []srcTok, i int) (string, bool) {
	if i == 0 || toks[i-1].kind != tokIdent || jsReserved[toks[i-1].text] {
		return "", false
	}
	if _, ok := jsParamListBeforeColon(toks, i-1); ok {
		return "", false
	}
	return toks[i-1].text, true
}

// jsMethodStart reports whether the identifier at i opens a class or object method, looking past the
// decorators a class member carries: `@Get('/x')` above `handler(req)` used to hide the method.
func jsMethodStart(toks []srcTok, i int) bool {
	if i+1 >= len(toks) || !toks[i+1].is("(") {
		return false
	}
	prev := jsMemberPrev(toks, i)
	if prev < 0 {
		return false
	}
	switch {
	case toks[prev].is("{") || toks[prev].is("}") || toks[prev].is(";") || toks[prev].is(","):
		return true
	case toks[prev].kind == tokIdent && (toks[prev].text == "async" || toks[prev].text == "static" || toks[prev].text == "get" || toks[prev].text == "set"):
		return true
	}
	return false
}

// jsMemberPrev returns the index of the token before the decorators that sit in front of the member at
// i, or -1 at the start of the file.
func jsMemberPrev(toks []srcTok, i int) int {
	j := i - 1
	for j >= 0 {
		start, ok := jsDecoratorStart(toks, j)
		if !ok {
			break
		}
		j = start - 1
	}
	return j
}

// jsDecoratorStart returns the index of the `@` opening the decorator that ends at j: `@Get`,
// `@Get('/x')` and `@ns.Get('/x')` are decorators, a plain call is not.
func jsDecoratorStart(toks []srcTok, j int) (int, bool) {
	if j >= len(toks) || j < 0 {
		return 0, false
	}
	if toks[j].is(")") {
		open := matchingOpen(toks, j)
		if open < 0 {
			return 0, false
		}
		j = open - 1
	}
	end := j
	for j >= 0 && (toks[j].kind == tokIdent || toks[j].is(".")) {
		j--
	}
	if j < 0 || j == end || !toks[j].is("@") {
		return 0, false
	}
	return j, true
}

func jsMethod(toks []srcTok, i int) (jsFunc, bool) {
	closeIdx := matchingClose(toks, i+1)
	if closeIdx < 0 {
		return jsFunc{}, false
	}
	params := jsParamNames(toks, i+1, closeIdx)
	k := jsSkipReturnType(toks, closeIdx+1)
	if k >= len(toks) || !toks[k].is("{") {
		return jsFunc{}, false
	}
	end := matchingClose(toks, k)
	if end < 0 {
		return jsFunc{}, false
	}
	return jsFunc{name: toks[i].text, params: params, from: k + 1, to: end, method: true}, true
}

func jsNameOrAnonymous(name string) string {
	if name == "" {
		return "<anonymous>"
	}
	return name
}

// jsAssignedName reads the name a function expression is bound to, from a variable, property or key.
func jsAssignedName(toks []srcTok, before int) string {
	j := before - 1
	for j >= 0 && toks[j].kind == tokIdent && (toks[j].text == "async" || toks[j].text == "static") {
		j--
	}
	if j < 0 || !(toks[j].is("=") || toks[j].is(":")) {
		return ""
	}
	j--
	var segments []string
	for j >= 0 && toks[j].kind == tokIdent {
		segments = append([]string{toks[j].text}, segments...)
		j--
		if j >= 0 && toks[j].is(".") {
			j--
			continue
		}
		break
	}
	return strings.Join(segments, ".")
}

func jsSkipTypeParams(toks []srcTok, j int) int {
	if j >= len(toks) || !toks[j].is("<") {
		return j
	}
	depth := 0
	for ; j < len(toks); j++ {
		switch toks[j].text {
		case "<":
			depth++
		case ">":
			depth--
			if depth == 0 {
				return j + 1
			}
		}
	}
	return j
}

func jsSkipReturnType(toks []srcTok, j int) int {
	if j >= len(toks) || !toks[j].is(":") {
		return j
	}
	for ; j < len(toks); j++ {
		if toks[j].is("{") {
			return j
		}
		if toks[j].is(";") || toks[j].is("=>") {
			return len(toks)
		}
	}
	return j
}

func jsParamNames(toks []srcTok, open, closeIdx int) []string {
	var names []string
	start := open + 1
	depth := 0
	for i := open + 1; i <= closeIdx; i++ {
		if i == closeIdx || (depth == 0 && toks[i].is(",")) {
			if name := jsParamName(toks, start, i); name != "" {
				names = append(names, name)
			}
			start = i + 1
			continue
		}
		if toks[i].kind == tokPunct {
			switch toks[i].text {
			case "(", "[", "{", "<", interpOpen:
				depth++
			case ")", "]", "}", ">", interpClose:
				depth--
			}
		}
	}
	return names
}

// jsParamName reads the bound name of one parameter, skipping a decorator, a destructured and a
// type-only pattern: the parameter `@Req() req` binds req.
func jsParamName(toks []srcTok, from, to int) string {
	if from >= to {
		return ""
	}
	if toks[from].is("{") || toks[from].is("[") {
		return ""
	}
	i := from
	for i < to && toks[i].is("@") {
		i++
		for i < to && (toks[i].kind == tokIdent || toks[i].is(".")) {
			i++
		}
		if i < to && toks[i].is("(") {
			closeIdx := matchingClose(toks, i)
			if closeIdx < 0 || closeIdx >= to {
				return ""
			}
			i = closeIdx + 1
		}
	}
	for ; i < to; i++ {
		if toks[i].kind != tokIdent || jsReserved[toks[i].text] {
			continue
		}
		switch toks[i].text {
		case "string", "number", "boolean", "any", "unknown", "void", "null", "undefined":
			return ""
		}
		return toks[i].text
	}
	return ""
}
