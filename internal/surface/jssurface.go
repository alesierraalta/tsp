package surface

import "strings"

// noteJSTokenizer names what the JavaScript/TypeScript half of the probe cannot see.
const noteJSTokenizer = "javascript/typescript rows come from a tokenizer, not a parser: comments, strings and regex literals are skipped and template interpolations are read, but JSX, decorators, prototype patching, property/object aliasing and taint crossing a function boundary are not tracked (heuristic)"

// jsLexer reads JavaScript and TypeScript tokens, dropping the text that must never count as code.
type jsLexer struct {
	src  string
	pos  int
	line int
	fail string
	toks []srcTok
}

// lexJS tokenizes a file; a non-empty reason names the string, template or comment that never closes.
func lexJS(src []byte) ([]srcTok, string) {
	l := &jsLexer{src: string(src), line: 1}
	if !l.lex(false) {
		return nil, l.fail
	}
	return l.toks, ""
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
			l.skipLine()
		case c == '/' && l.at(1) == '*':
			if !l.skipBlockComment() {
				return false
			}
		case c == '\'' || c == '"':
			if !l.lexQuoted() {
				return false
			}
		case c == '`':
			if !l.lexTemplate() {
				return false
			}
		case c == '/' && l.regexAllowed():
			if !l.lexRegex() {
				return false
			}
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

// lexTemplate reads a template literal, lexing ${...} interpolations as ordinary tokens.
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
			l.pos += 2
			if !l.lex(true) {
				return false
			}
			if l.pos < len(l.src) && l.src[l.pos] == '}' {
				l.pos++
			}
		default:
			l.pos++
		}
	}
	l.fail = "unterminated template literal"
	return false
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
		case ")", "]", "}", "++", "--":
			return false
		}
		return true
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
	p := jsArrowSignatureEnd(toks, i-1)
	var params []string
	var before int
	switch {
	case p >= 0 && toks[p].is(")"):
		open := matchingOpen(toks, p)
		if open < 0 {
			return jsFunc{}, false
		}
		params = jsParamNames(toks, open, p)
		before = open
	case p >= 0 && toks[p].kind == tokIdent:
		params = []string{toks[p].text}
		before = p
	default:
		return jsFunc{}, false
	}
	name := jsNameOrAnonymous(jsAssignedName(toks, before))
	body := i + 1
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
	return jsFunc{name: name, params: params, from: body, to: stmtEnd(toks, body, len(toks))}, true
}

// jsArrowSignatureEnd steps back over a `: ReturnType` annotation that sits between the parameter
// list and the arrow, the way jsFunctionDecl and jsMethod already skip it on their way forward, so
// the parameters and the name are read from the list itself.
func jsArrowSignatureEnd(toks []srcTok, p int) int {
	if p < 0 || toks[p].is(")") {
		return p
	}
	depth := 0
	for j := p; j >= 0; j-- {
		t := toks[j]
		if t.kind != tokPunct {
			continue
		}
		switch t.text {
		case ")", "]", "}":
			depth++
		case "(", "[", "{":
			if depth == 0 {
				return p
			}
			depth--
		case ":", "=", ";":
			if depth == 0 {
				if j-1 >= 0 && toks[j-1].is(")") {
					return j - 1
				}
				return p
			}
		}
	}
	return p
}

// jsMethodStart reports whether the identifier at i opens a class or object method.
func jsMethodStart(toks []srcTok, i int) bool {
	if i+1 >= len(toks) || !toks[i+1].is("(") {
		return false
	}
	if i == 0 {
		return false
	}
	prev := toks[i-1]
	switch {
	case prev.is("{") || prev.is("}") || prev.is(";") || prev.is(","):
		return true
	case prev.kind == tokIdent && (prev.text == "async" || prev.text == "static" || prev.text == "get" || prev.text == "set"):
		return true
	}
	return false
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
			case "(", "[", "{", "<":
				depth++
			case ")", "]", "}", ">":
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
