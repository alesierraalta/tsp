package quality

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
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

func cStyleBraceSpec(funcPattern *regexp.Regexp, quotes string) langSpec {
	return langSpec{
		style:        styleBrace,
		lineComments: []string{"//"},
		blockOpen:    "/*",
		blockClose:   "*/",
		quotes:       quotes,
		funcPattern:  funcPattern,
	}
}

// langSpecs maps each language returned by languageOf to its heuristic syntax rules.
// Adding a new language means adding a table entry here, not new detector code.
var langSpecs = map[string]langSpec{
	"javascript": cStyleBraceSpec(reJSFunc, "\"'`"),
	"typescript": cStyleBraceSpec(reJSFunc, "\"'`"),
	"rust":       cStyleBraceSpec(reRustFunc, "\""),
	"java":       cStyleBraceSpec(reJavaCFunc, "\"'"),
	"c/c++":      cStyleBraceSpec(reJavaCFunc, "\"'"),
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
	spec := cStyleBraceSpec(reJavaCFunc, "\"'")
	spec.lineComments = []string{"//", "#"}
	return spec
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

type depthFrame struct {
	name  string
	start int
	depth int // block depth before the function opened
}

func closeAtDepth(stack []depthFrame, depth, endLine int, spans []funcSpan) ([]depthFrame, []funcSpan) {
	for len(stack) > 0 && depth == stack[len(stack)-1].depth {
		top := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		spans = append(spans, funcSpan{name: top.name, start: top.start, end: endLine})
	}
	return stack, spans
}

type braceScanner struct {
	spec           langSpec
	stack          []depthFrame
	waiting        *depthFrame
	spans          []funcSpan
	depth          int
	inBlockComment bool
	quote          byte
}

func (s *braceScanner) scanLine(line string, lineNo int) {
	if !s.inBlockComment && s.quote == 0 && s.waiting == nil {
		if name, ok := matchFuncName(s.spec.funcPattern, line); ok {
			p := depthFrame{name: name, start: lineNo, depth: s.depth}
			s.waiting = &p
		}
	}
	for j := 0; j < len(line); j++ {
		advance, stop := s.stepChar(line, j, lineNo)
		if stop {
			return
		}
		j += advance
	}
}

func (s *braceScanner) stepChar(line string, j, lineNo int) (int, bool) {
	if s.inBlockComment {
		if s.spec.blockClose != "" && strings.HasPrefix(line[j:], s.spec.blockClose) {
			s.inBlockComment = false
			return len(s.spec.blockClose) - 1, false
		}
		return 0, false
	}
	c := line[j]
	if s.quote != 0 {
		if c == '\\' {
			return 1, false
		}
		if c == s.quote {
			s.quote = 0
		}
		return 0, false
	}
	if isLineCommentAt(line, j, s.spec.lineComments) {
		return 0, true
	}
	if s.spec.blockOpen != "" && strings.HasPrefix(line[j:], s.spec.blockOpen) {
		s.inBlockComment = true
		return len(s.spec.blockOpen) - 1, false
	}
	if strings.IndexByte(s.spec.quotes, c) >= 0 {
		s.quote = c
		return 0, false
	}
	s.handleBrace(c, lineNo)
	return 0, false
}

func (s *braceScanner) handleBrace(c byte, lineNo int) {
	switch c {
	case '{':
		if s.waiting != nil {
			p := *s.waiting
			p.depth = s.depth
			s.stack = append(s.stack, p)
			s.waiting = nil
		}
		s.depth++
	case '}':
		if s.depth > 0 {
			s.depth--
		}
		s.stack, s.spans = closeAtDepth(s.stack, s.depth, lineNo, s.spans)
	}
}

// detectBraceFunctions tracks brace depth while ignoring braces inside strings and comments.
func detectBraceFunctions(lines []string, spec langSpec) []funcSpan {
	s := braceScanner{spec: spec}
	for i, line := range lines {
		s.scanLine(line, i+1)
	}
	return s.spans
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
	var stack []depthFrame
	var spans []funcSpan
	depth := 0

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || isCommentLine(trimmed, spec) {
			continue
		}
		if name, ok := matchFuncName(spec.funcPattern, line); ok {
			stack = append(stack, depthFrame{name: name, start: i + 1, depth: depth})
			depth++
			continue
		}
		if reRubyOpenKw.MatchString(trimmed) {
			depth++
			continue
		}
		if reRubyEndKw.MatchString(trimmed) {
			if depth > 0 {
				depth--
			}
			stack, spans = closeAtDepth(stack, depth, i+1, spans)
		}
	}
	return spans
}

func countCandidateFuncs(root string, goFiles, sourceFiles []string, d Deps) (map[[32]byte]int, map[[32]byte]int) {
	return countGoFuncs(root, goFiles, d), countHeuristicFuncs(root, sourceFiles, d)
}

func countGoFuncs(root string, goFiles []string, d Deps) map[[32]byte]int {
	counts := map[[32]byte]int{}
	for _, rel := range goFiles {
		body, lines, ok := readSourceLines(root, rel, d)
		if !ok {
			continue
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, filepath.Join(root, rel), body, 0)
		if err != nil {
			continue
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			counts[hashNormalizedBody(lines, fset.Position(fn.Body.Lbrace).Line, fset.Position(fn.Body.Rbrace).Line)]++
		}
	}
	return counts
}

func countHeuristicFuncs(root string, sourceFiles []string, d Deps) map[[32]byte]int {
	counts := map[[32]byte]int{}
	for _, rel := range sourceFiles {
		language, isSource := languageOf(rel)
		if !isSource || language == "go" {
			continue
		}
		body, lines, ok := readSourceLines(root, rel, d)
		if !ok {
			continue
		}
		for _, fn := range detectFunctions(body, specFor(language)) {
			counts[hashNormalizedBody(lines, fn.start, fn.end)]++
		}
	}
	return counts
}
