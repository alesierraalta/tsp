package surface

// srcTok is one lexical token of a file read without a parser. Strings, comments and regular
// expressions are dropped, so text that only looks like a sink is never one.
type srcTokKind int

const (
	tokIdent srcTokKind = iota
	tokNumber
	tokString
	tokPunct
)

type srcTok struct {
	kind srcTokKind
	text string
	line int
	col  int
}

func (t srcTok) is(punct string) bool { return t.kind == tokPunct && t.text == punct }

func (t srcTok) word(word string) bool { return t.kind == tokIdent && t.text == word }

// interpOpen and interpClose bracket a template interpolation, `${...}`. They pair like a bracket, and
// the scans that end or split an expression a hole can sit in — scanEnd, argumentSpans — count them as
// one group, so a comma inside a hole never ends or splits the expression around it. They are not
// `{`/`}`: no test for a block or an object literal mistakes a hole for one.
const (
	interpOpen  = "${"
	interpClose = "}$"
)

// closers pairs each opening bracket with the token that closes it.
var closers = map[string]string{"(": ")", "[": "]", "{": "}", interpOpen: interpClose}

// matchingClose returns the index of the token closing the bracket at open, or -1.
func matchingClose(toks []srcTok, open int) int {
	if open < 0 || open >= len(toks) {
		return -1
	}
	close, ok := closers[toks[open].text]
	if !ok || toks[open].kind != tokPunct {
		return -1
	}
	depth := 0
	for i := open; i < len(toks); i++ {
		switch {
		case toks[i].kind != tokPunct:
		case toks[i].text == toks[open].text:
			depth++
		case toks[i].text == close:
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// matchingOpen returns the index of the token opening the bracket closed at close, or -1.
func matchingOpen(toks []srcTok, close int) int {
	if close < 0 || close >= len(toks) {
		return -1
	}
	open, ok := map[string]string{")": "(", "]": "[", "}": "{", interpClose: interpOpen}[toks[close].text]
	if !ok || toks[close].kind != tokPunct {
		return -1
	}
	depth := 0
	for i := close; i >= 0; i-- {
		switch {
		case toks[i].kind != tokPunct:
		case toks[i].text == toks[close].text:
			depth++
		case toks[i].text == open:
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

// chainAt reads ident (. ident)* starting at i and returns the segments with the index after them.
func chainAt(toks []srcTok, i int) ([]string, int) {
	var chain []string
	for i < len(toks) {
		if toks[i].kind != tokIdent {
			return chain, i
		}
		chain = append(chain, toks[i].text)
		if i+1 < len(toks) && toks[i+1].is(".") && i+2 < len(toks) && toks[i+2].kind == tokIdent {
			i += 2
			continue
		}
		return chain, i + 1
	}
	return chain, i
}

// lineContinuation lists the tokens after which a line break does not end a statement.
var lineContinuation = map[string]bool{
	",": true, ".": true, "=": true, "+": true, "-": true, "*": true, "/": true, "%": true,
	"&&": true, "||": true, "??": true, "?": true, ":": true, "=>": true, "(": true,
	"[": true, "{": true, "+=": true, "-=": true, "*=": true, "/=": true, "==": true,
	"===": true, "!=": true, "!==": true, "<": true, ">": true, "<=": true, ">=": true,
	"&": true, "|": true, "^": true, "!": true,
}

// continuesStatement lists the tokens a line may start with and still continue the expression above it,
// so `foo\n.bar()` and `cond\n? a : b` are one statement rather than one statement each.
var continuesStatement = map[string]bool{
	".": true, "?.": true, "?": true, ":": true, "+": true, "-": true, "*": true, "/": true,
	"%": true, "**": true, "&&": true, "||": true, "??": true, "==": true, "===": true,
	"!=": true, "!==": true, "<": true, ">": true, "<=": true, ">=": true, "&": true,
	"|": true, "^": true, "<<": true, ">>": true,
}

// stmtEnd returns the index where the statement starting at from ends: the first semicolon or closing
// bracket at depth zero, or the first line break that sits between statements — after a token no line
// continues from, before a token that continues nothing.
func stmtEnd(toks []srcTok, from, to int) int { return scanEnd(toks, from, to, false) }

// arrowBodyEnd returns the index where a concise arrow body starting at from ends. The body is an
// assignment expression, so a comma at depth zero ends it where the same comma continues a statement;
// bounding it this way keeps one arrow of a flat list from reading the arrows after it.
func arrowBodyEnd(toks []srcTok, from, to int) int { return scanEnd(toks, from, to, true) }

func scanEnd(toks []srcTok, from, to int, stopComma bool) int {
	if from >= to {
		return to
	}
	depth := 0
	prev := toks[from]
	for i := from; i < to; i++ {
		t := toks[i]
		closedGroup := false
		if t.kind == tokPunct {
			switch t.text {
			case "(", "[", "{", interpOpen:
				depth++
			case ")", "]", "}", interpClose:
				if depth == 0 {
					return i
				}
				depth--
				closedGroup = true
			case ";":
				if depth == 0 {
					return i
				}
			case ",":
				if stopComma && depth == 0 {
					return i
				}
			}
		}
		// A line break ends the statement only where it sits between statements: a bracket closed on
		// this line leaves the group that spans the break, and a token that continues the expression
		// above it — `foo\n.bar()`, `cond\n? a : b` — leaves one statement.
		if i > from && depth == 0 && !closedGroup && t.line > prev.line &&
			!lineContinuation[prev.text] && !continuesStatement[t.text] {
			return i
		}
		prev = t
	}
	return to
}

// spanLines reports the first and last line a token span covers.
func spanLines(toks []srcTok, from, to int) (int, int) {
	if from < 0 || from >= len(toks) || from >= to {
		return 0, 0
	}
	return toks[from].line, toks[to-1].line
}

// lineGuard is a guard active for one variable over a line range; end 0 means the rest of the function.
type lineGuard struct {
	start int
	end   int
	desc  string
}

// guardAt returns the guard description that covers line for name, or "".
func guardAt(guards map[string][]lineGuard, line int, name string) string {
	for _, g := range guards[name] {
		if g.start <= line && (g.end == 0 || line <= g.end) {
			return g.desc
		}
	}
	return ""
}

func isIdentStart(c byte) bool {
	return c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9')
}
