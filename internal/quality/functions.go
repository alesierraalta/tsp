package quality

import (
	"regexp"
	"strings"
)

type blockStyle int

const (
	styleNone blockStyle = iota
	styleBrace
	styleIndent
	styleKeyword
)

type langSpec struct {
	style         blockStyle
	lineComments  []string
	blockOpen     string
	blockClose    string
	quotes        string
	funcPattern   *regexp.Regexp
	blockKeywords []string
	endKeyword    string
}

var (
	reJSFunc     = regexp.MustCompile(`^\s*(?:export\s+)?(?:default\s+)?(?:async\s+)?function\s*\*?\s*([A-Za-z_$][\w$]*)\s*\(`)
	reRustFunc   = regexp.MustCompile(`^\s*(?:pub(?:\([^)]*\))?\s+)?(?:async\s+|unsafe\s+|const\s+|extern\s+(?:"[^"]*"\s+)?)*fn\s+([A-Za-z_]\w*)\b`)
	reJavaCFunc  = regexp.MustCompile(`^\s*(?:(?:public|private|protected|static|final|abstract|synchronized|virtual|override|async|inline|constexpr|const)\s+)*[A-Za-z_][\w<>\[\], *&]*\s+([A-Za-z_]\w*)\s*\([^;]*$`)
	rePyFunc     = regexp.MustCompile(`^\s*(?:async\s+)?(?:def|class)\s+([A-Za-z_]\w*)\b`)
	reRubyFunc   = regexp.MustCompile(`^\s*def\s+(?:self\.)?([A-Za-z_]\w*[!?=]?)\b`)
	reShellFunc  = regexp.MustCompile(`^\s*(?:function\s+([A-Za-z_]\w*)\s*(?:\(\s*\))?|([A-Za-z_]\w*)\s*\(\s*\))\s*\{?`)
	reRubyOpenKw = regexp.MustCompile(`^(?:def|class|module|if|unless|case|while|until|for|begin)\b|\bdo(?:\s+\|[^|]*\|)?\s*$`)
	reRubyEndKw  = regexp.MustCompile(`^end\b`)
)

// langSpecs maps each language returned by languageOf to its heuristic syntax rules.
// Adding a new language means adding a table entry here, not new detector code.
var langSpecs = map[string]langSpec{
	"javascript": {
		style:        styleBrace,
		lineComments: []string{"//"},
		blockOpen:    "/*",
		blockClose:   "*/",
		quotes:       "\"'`",
		funcPattern:  reJSFunc,
	},
	"typescript": {
		style:        styleBrace,
		lineComments: []string{"//"},
		blockOpen:    "/*",
		blockClose:   "*/",
		quotes:       "\"'`",
		funcPattern:  reJSFunc,
	},
	"rust": {
		style:        styleBrace,
		lineComments: []string{"//"},
		blockOpen:    "/*",
		blockClose:   "*/",
		quotes:       "\"",
		funcPattern:  reRustFunc,
	},
	"java": {
		style:        styleBrace,
		lineComments: []string{"//"},
		blockOpen:    "/*",
		blockClose:   "*/",
		quotes:       "\"'",
		funcPattern:  reJavaCFunc,
	},
	"c/c++": {
		style:        styleBrace,
		lineComments: []string{"//"},
		blockOpen:    "/*",
		blockClose:   "*/",
		quotes:       "\"'",
		funcPattern:  reJavaCFunc,
	},
	"python": {
		style:        styleIndent,
		lineComments: []string{"#"},
		quotes:       "\"'",
		funcPattern:  rePyFunc,
	},
	"ruby": {
		style:         styleKeyword,
		lineComments:  []string{"#"},
		quotes:        "\"'",
		funcPattern:   reRubyFunc,
		blockKeywords: []string{"def", "class", "module", "if", "unless", "case", "while", "until", "for", "begin", "do"},
		endKeyword:    "end",
	},
	"shell": {
		style:        styleBrace,
		lineComments: []string{"#"},
		quotes:       "\"'",
		funcPattern:  reShellFunc,
	},
	"go": {
		style:        styleNone,
		lineComments: []string{"//"},
		blockOpen:    "/*",
		blockClose:   "*/",
		quotes:       "\"'`",
	},
}

type funcSpan struct {
	name  string
	start int // 1-based line
	end   int // 1-based line, inclusive
}

// specFor returns the syntax spec for a language, with a conservative fallback for unclassified files.
func specFor(language string) langSpec {
	if s, ok := langSpecs[language]; ok {
		return s
	}
	return langSpec{
		style:        styleBrace,
		lineComments: []string{"//", "#"},
		blockOpen:    "/*",
		blockClose:   "*/",
		quotes:       "\"'",
		funcPattern:  reJavaCFunc,
	}
}

// matchFuncName returns the first non-empty capture group from re.
func matchFuncName(re *regexp.Regexp, line string) (string, bool) {
	if re == nil {
		return "", false
	}
	m := re.FindStringSubmatch(line)
	if len(m) < 2 {
		return "", false
	}
	for _, g := range m[1:] {
		if g != "" {
			return g, true
		}
	}
	return "", false
}

// detectFunctions finds heuristic function boundaries for non-Go source files.
func detectFunctions(body []byte, spec langSpec) []funcSpan {
	lines := strings.Split(string(body), "\n")
	switch spec.style {
	case styleBrace:
		return detectBraceFunctions(lines, spec)
	case styleIndent:
		return detectIndentFunctions(lines, spec)
	case styleKeyword:
		return detectKeywordFunctions(lines, spec)
	default:
		return nil
	}
}

// detectBraceFunctions tracks brace depth while ignoring braces inside strings and comments.
func detectBraceFunctions(lines []string, spec langSpec) []funcSpan {
	var spans []funcSpan
	type pendingFn struct {
		name  string
		start int
		depth int // brace depth before the opening '{'
	}
	var stack []pendingFn
	var waiting *pendingFn

	depth := 0
	inBlockComment := false
	var quote byte

	for i, line := range lines {
		lineNo := i + 1
		if !inBlockComment && quote == 0 {
			if name, ok := matchFuncName(spec.funcPattern, line); ok && waiting == nil {
				p := pendingFn{name: name, start: lineNo, depth: depth}
				waiting = &p
			}
		}

		for j := 0; j < len(line); j++ {
			c := line[j]
			if inBlockComment {
				if spec.blockClose != "" && strings.HasPrefix(line[j:], spec.blockClose) {
					inBlockComment = false
					j += len(spec.blockClose) - 1
				}
				continue
			}
			if quote != 0 {
				if c == '\\' {
					j++
					continue
				}
				if c == quote {
					quote = 0
				}
				continue
			}
			if isLineCommentAt(line, j, spec.lineComments) {
				break
			}
			if spec.blockOpen != "" && strings.HasPrefix(line[j:], spec.blockOpen) {
				inBlockComment = true
				j += len(spec.blockOpen) - 1
				continue
			}
			if strings.IndexByte(spec.quotes, c) >= 0 {
				quote = c
				continue
			}
			if c == '{' {
				if waiting != nil {
					p := *waiting
					p.depth = depth
					stack = append(stack, p)
					waiting = nil
				}
				depth++
			} else if c == '}' {
				depth--
				if depth < 0 {
					depth = 0
				}
				for len(stack) > 0 && depth == stack[len(stack)-1].depth {
					top := stack[len(stack)-1]
					stack = stack[:len(stack)-1]
					spans = append(spans, funcSpan{name: top.name, start: top.start, end: lineNo})
				}
			}
		}
	}
	return spans
}

func isLineCommentAt(line string, idx int, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(line[idx:], p) {
			return true
		}
	}
	return false
}

func isCommentLine(trimmed string, spec langSpec) bool {
	for _, p := range spec.lineComments {
		if strings.HasPrefix(trimmed, p) {
			return true
		}
	}
	return strings.HasPrefix(trimmed, "*") || (spec.blockOpen != "" && strings.HasPrefix(trimmed, spec.blockOpen))
}

// leadingIndent counts leading whitespace columns (tab = 4 spaces).
func leadingIndent(line string) int {
	n := 0
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case ' ':
			n++
		case '\t':
			n += 4
		default:
			return n
		}
	}
	return n
}

// detectIndentFunctions tracks Python-style indentation blocks under def/class headers.
func detectIndentFunctions(lines []string, spec langSpec) []funcSpan {
	type frame struct {
		name      string
		start     int
		indent    int
		lastNonWS int
	}
	var stack []frame
	var spans []funcSpan

	for i, line := range lines {
		lineNo := i + 1
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || isCommentLine(trimmed, spec) {
			continue
		}
		indent := leadingIndent(line)
		for len(stack) > 0 && indent <= stack[len(stack)-1].indent {
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			spans = append(spans, funcSpan{name: top.name, start: top.start, end: top.lastNonWS})
		}
		for k := range stack {
			stack[k].lastNonWS = lineNo
		}
		if name, ok := matchFuncName(spec.funcPattern, line); ok {
			stack = append(stack, frame{name: name, start: lineNo, indent: indent, lastNonWS: lineNo})
		}
	}
	for len(stack) > 0 {
		top := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		spans = append(spans, funcSpan{name: top.name, start: top.start, end: top.lastNonWS})
	}
	return spans
}

// detectKeywordFunctions provides best-effort def...end tracking for keyword-delimited languages (e.g. Ruby).
func detectKeywordFunctions(lines []string, spec langSpec) []funcSpan {
	type frame struct {
		name  string
		start int
		depth int
	}
	var stack []frame
	var spans []funcSpan
	depth := 0

	for i, line := range lines {
		lineNo := i + 1
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || isCommentLine(trimmed, spec) {
			continue
		}
		if name, ok := matchFuncName(spec.funcPattern, line); ok {
			stack = append(stack, frame{name: name, start: lineNo, depth: depth})
			depth++
			continue
		}
		if reRubyOpenKw.MatchString(trimmed) {
			depth++
			continue
		}
		if reRubyEndKw.MatchString(trimmed) {
			depth--
			if depth < 0 {
				depth = 0
			}
			for len(stack) > 0 && depth == stack[len(stack)-1].depth {
				top := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				spans = append(spans, funcSpan{name: top.name, start: top.start, end: lineNo})
			}
		}
	}
	return spans
}
