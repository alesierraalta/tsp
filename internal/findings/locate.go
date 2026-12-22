package findings

import (
	"crypto/sha256"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/alesierraalta/tsp/internal/surface"
)

func digest(body string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(body))) }

func locate(root, name string, files []string) (string, string, string) {
	for _, file := range files {
		if file == "" || filepath.IsAbs(file) || file == ".." || strings.HasPrefix(filepath.Clean(file), ".."+string(filepath.Separator)) {
			continue
		}
		data, e := os.ReadFile(filepath.Join(root, file))
		if e != nil {
			continue
		}
		source := string(data)
		var body, promise string
		switch {
		case strings.HasSuffix(file, "_test.go"):
			i := strings.LastIndex(name, ".Test")
			if i < 0 {
				continue
			}
			test := strings.Split(name[i+1:], "/")[0]
			pkg := name[:i]
			dir := filepath.ToSlash(filepath.Dir(file))
			if dir != "." && !strings.HasSuffix(pkg, "/"+dir) {
				continue
			}
			fs := token.NewFileSet()
			tree, e := parser.ParseFile(fs, file, data, parser.ParseComments)
			if e != nil {
				continue
			}
			for _, decl := range tree.Decls {
				f, ok := decl.(*ast.FuncDecl)
				if !ok || f.Name.Name != test || f.Body == nil {
					continue
				}
				body = source[fs.Position(f.Body.Pos()).Offset:fs.Position(f.Body.End()).Offset]
				if f.Doc != nil {
					promise = first(f.Doc.Text())
				}
				break
			}
		case strings.HasSuffix(file, ".py"):
			parts := strings.Split(name, "::")
			if len(parts) < 2 || filepath.ToSlash(file) != parts[0] {
				continue
			}
			test := strings.Split(parts[len(parts)-1], "[")[0]
			body, promise = pythonBody(source, test, parts[1:len(parts)-1])
		case strings.HasSuffix(file, ".rs"):
			body, promise = rustBody(source, name)
		case strings.HasSuffix(file, ".js") || strings.HasSuffix(file, ".mjs") || strings.HasSuffix(file, ".cjs") || strings.HasSuffix(file, ".ts") || strings.HasSuffix(file, ".tsx") || strings.HasSuffix(file, ".jsx") || strings.HasSuffix(file, ".mts") || strings.HasSuffix(file, ".cts"):
			body, promise = nodeBody(source, name)
		}
		// A runner that cannot load a test file reports it under the file's own name: the whole file is the witness.
		// A test named after its own path is read above, so the narrower body stays what a review compares.
		if body == "" && filepath.ToSlash(name) == filepath.ToSlash(file) {
			body = source
		}
		if body != "" {
			return file, digest(body), promise
		}
	}
	return "", "", ""
}

// relocate finds a recorded test wherever it lives now. want, when set, is the body a match must have: a test that
// carries the same name in another file is a different test, so a verdict is never moved onto it.
func relocate(root string, f Finding, want string) (string, string, string) {
	if strings.HasSuffix(f.File, "_test.go") {
		files, _ := filepath.Glob(filepath.Join(root, filepath.Dir(f.File), "*_test.go"))
		for i, file := range files {
			files[i], _ = filepath.Rel(root, file)
		}
		return locateMatching(root, f.Test, files, want)
	}
	var files []string
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entry.IsDir() {
			if entry.Name() == ".git" || entry.Name() == "node_modules" || entry.Name() == ".venv" || entry.Name() == "__pycache__" {
				return filepath.SkipDir
			}
			return nil
		}
		file, err := filepath.Rel(root, path)
		if err == nil {
			files = append(files, file)
		}
		return nil
	})
	for _, file := range files {
		name := f.Test
		if parts := strings.SplitN(name, "::", 2); len(parts) == 2 && strings.HasSuffix(file, ".py") {
			name = filepath.ToSlash(file) + "::" + parts[1]
		}
		if found, fingerprint, promise := locateMatching(root, name, []string{file}, want); found != "" {
			return found, fingerprint, promise
		}
	}
	return "", "", ""
}

// locateMatching is locate restricted to a body fingerprint: with want empty it takes the first match, otherwise the
// first file whose test has that body.
func locateMatching(root, name string, files []string, want string) (string, string, string) {
	if want == "" {
		return locate(root, name, files)
	}
	for _, file := range files {
		if found, fingerprint, promise := locate(root, name, []string{file}); found != "" && fingerprint == want {
			return found, fingerprint, promise
		}
	}
	return "", "", ""
}

func first(s string) string    { return strings.TrimSpace(strings.Split(strings.TrimSpace(s), "\n")[0]) }
func indentation(s string) int { return len(s) - len(strings.TrimLeft(s, " \t")) }

var pyDefinition = regexp.MustCompile(`^(?:async\s+)?def\s+([A-Za-z_][A-Za-z_0-9]*)\s*\(`)
var pyClass = regexp.MustCompile(`^class\s+([A-Za-z_][A-Za-z_0-9]*)`)

func pythonBody(source, test string, parents []string) (string, string) {
	lines := strings.SplitAfter(source, "\n")
	class := ""
	classIndent := -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		indent := indentation(line)
		if trimmed != "" && !strings.HasPrefix(trimmed, "#") && indent <= classIndent {
			class = ""
			classIndent = -1
		}
		if m := pyClass.FindStringSubmatch(trimmed); m != nil {
			class = m[1]
			classIndent = indent
			continue
		}
		m := pyDefinition.FindStringSubmatch(trimmed)
		if m == nil || m[1] != test {
			continue
		}
		if len(parents) > 0 && class != parents[len(parents)-1] {
			continue
		}
		if len(parents) == 0 && class != "" {
			continue
		}
		end := i + 1
		for end < len(lines) {
			text := strings.TrimSpace(lines[end])
			if text != "" && indentation(lines[end]) <= indent {
				break
			}
			end++
		}
		start := pythonDecoratorStart(lines, i)
		if start < 0 {
			return "", ""
		}
		promise := commentPromise(lines[:start], "#")
		for j := i + 1; j < end; j++ {
			s := strings.TrimSpace(lines[j])
			if s == "" {
				continue
			}
			for _, quote := range []string{"\"\"\"", "'''"} {
				if strings.HasPrefix(s, quote) {
					doc := strings.TrimSpace(strings.Join(lines[j:end], ""))
					doc = strings.TrimPrefix(doc, quote)
					if close := strings.Index(doc, quote); close >= 0 {
						doc = doc[:close]
					}
					promise = first(doc)
				}
			}
			break
		}
		return strings.TrimRight(strings.Join(lines[start:end], ""), " \t\r\n"), promise
	}
	return "", ""
}

func pythonDecoratorStart(lines []string, def int) int {
	start := def
	stack := ""
	triple := ""
	for i, line := range lines[:def] {
		text := strings.TrimSpace(line)
		if stack == "" && triple == "" {
			if text == "" || strings.HasPrefix(text, "#") {
				continue
			}
			if !strings.HasPrefix(text, "@") || indentation(line) != indentation(lines[def]) {
				start = def
				continue
			}
			if start == def {
				start = i
			}
		}
		for j := 0; j < len(line); j++ {
			c := line[j]
			if triple != "" {
				if c == '\\' {
					j++
				} else if strings.HasPrefix(line[j:], triple) {
					j += 2
					triple = ""
				}
				continue
			}
			if c == '#' {
				break
			}
			if c == '\'' || c == '"' {
				if delimiter := strings.Repeat(string(c), 3); strings.HasPrefix(line[j:], delimiter) {
					triple = delimiter
					j += 2
					continue
				}
				end := quotedEnd(line, j)
				if end <= j+1 || line[end-1] != c {
					return -1
				}
				j = end - 1
				continue
			}
			if strings.ContainsRune("([{", rune(c)) {
				stack += string(c)
			} else if close := strings.IndexByte(")]}", c); close >= 0 {
				if len(stack) == 0 || stack[len(stack)-1] != "([{"[close] {
					return -1
				}
				stack = stack[:len(stack)-1]
			} else if c == '\\' {
				return -1
			}
		}
	}
	if stack != "" || triple != "" {
		return -1
	}
	return start
}

func commentPromise(lines []string, marker string) string {
	promise := ""
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(line, marker) {
			break
		}
		promise = strings.TrimSpace(strings.TrimPrefix(line, marker))
	}
	return promise
}

// quotedEnd also skips template literals, so delimiters in strings never balance a call.
func quotedEnd(s string, start int) int {
	quote := s[start]
	for i := start + 1; i < len(s); i++ {
		if s[i] == '\\' {
			i++
			continue
		}
		if s[i] == quote {
			return i + 1
		}
	}
	return len(s)
}
func commentEnd(s string, i int) int {
	if strings.HasPrefix(s[i:], "//") {
		if n := strings.IndexByte(s[i:], '\n'); n >= 0 {
			return i + n
		}
		return len(s)
	}
	if strings.HasPrefix(s[i:], "/*") {
		if n := strings.Index(s[i+2:], "*/"); n >= 0 {
			return i + 2 + n + 2
		}
		return len(s)
	}
	return i
}

var rustItem = regexp.MustCompile(`\b(mod|fn)\s+([A-Za-z_][A-Za-z_0-9]*)\s*`)
var rustAttribute = regexp.MustCompile(`(?s)#\[[^\]]*\]\s*$`)
var rustTest = regexp.MustCompile(`(?m)#\[\s*test\s*\]`)

func rustBody(source, name string) (string, string) {
	// Mask literals and comments without changing byte offsets.
	masked := []byte(source)
	for i := 0; i < len(source); i++ {
		end := commentEnd(source, i)
		if end == i && (source[i] == '"' || (source[i] == '\'' && i+2 < len(source) && source[i+2] == '\'')) {
			end = quotedEnd(source, i)
		}
		if end > i {
			for j := i; j < end; j++ {
				if masked[j] != '\n' {
					masked[j] = ' '
				}
			}
			i = end - 1
		}
	}
	text := string(masked)
	type module struct {
		name string
		end  int
	}
	var parents []module
	for _, m := range rustItem.FindAllStringSubmatchIndex(text, -1) {
		start := m[0]
		for len(parents) > 0 && parents[len(parents)-1].end < start {
			parents = parents[:len(parents)-1]
		}
		kind, item := text[m[2]:m[3]], text[m[4]:m[5]]
		brace := strings.IndexByte(text[m[1]:], '{')
		if brace < 0 {
			continue
		}
		brace += m[1]
		if strings.Contains(text[m[1]:brace], ";") {
			continue
		}
		depth, end := 0, -1
		for i := brace; i < len(text); i++ {
			if text[i] == '{' {
				depth++
			}
			if text[i] == '}' {
				depth--
				if depth == 0 {
					end = i + 1
					break
				}
			}
		}
		if end < 0 {
			continue
		}
		if kind == "mod" {
			parents = append(parents, module{item, end})
			continue
		}
		var parts []string
		for _, p := range parents {
			parts = append(parts, p.name)
		}
		parts = append(parts, item)
		if strings.Join(parts, "::") != name {
			continue
		}
		line := strings.LastIndexByte(source[:start], '\n') + 1
		attributeStart := line
		for {
			match := rustAttribute.FindStringIndex(source[:attributeStart])
			if match == nil {
				break
			}
			attributeStart = match[0]
		}
		body := source[attributeStart:end]
		if !rustTest.MatchString(body[:brace-attributeStart]) {
			continue
		}
		prefix := strings.TrimRight(source[:attributeStart], " \t")
		lines := strings.Split(prefix, "\n")
		return body, commentPromise(lines[:len(lines)-1], "//")
	}
	return "", ""
}

func nodeBody(source, name string) (string, string) {
	type ancestor struct {
		name string
		end  int
	}
	var parents []ancestor
	spans := surface.JSSkipSpans(source)
	for i := 0; i < len(source); {
		if end := skipSpan(spans, i); end != i {
			i = end
			continue
		}
		start := i
		if !((source[i] >= 'a' && source[i] <= 'z') || (source[i] >= 'A' && source[i] <= 'Z') || source[i] == '_' || source[i] == '$') {
			i++
			continue
		}
		i++
		for i < len(source) && ((source[i] >= 'a' && source[i] <= 'z') || (source[i] >= 'A' && source[i] <= 'Z') || (source[i] >= '0' && source[i] <= '9') || source[i] == '_' || source[i] == '$') {
			i++
		}
		word := source[start:i]
		if word != "test" && word != "it" && word != "describe" {
			continue
		}
		j := i
		for j < len(source) && strings.ContainsRune(" \t\r\n", rune(source[j])) {
			j++
		}
		if j >= len(source) || source[j] != '(' {
			continue
		}
		call := j
		j++
		for j < len(source) && strings.ContainsRune(" \t\r\n", rune(source[j])) {
			j++
		}
		if j >= len(source) || (source[j] != '\'' && source[j] != '"' && source[j] != '`') {
			continue
		}
		end := skipSpan(spans, j)
		if end <= j+1 {
			continue
		}
		literal := source[j+1 : end-1]
		var decoded strings.Builder
		for remaining := literal; remaining != ""; {
			value, _, tail, err := strconv.UnquoteChar(remaining, source[j])
			if err != nil {
				break
			}
			decoded.WriteRune(value)
			remaining = tail
		}
		if decoded.Len() > 0 {
			literal = decoded.String()
		}
		for len(parents) > 0 && parents[len(parents)-1].end < start {
			parents = parents[:len(parents)-1]
		}
		var titles []string
		for _, p := range parents {
			titles = append(titles, p.name)
		}
		titles = append(titles, literal)
		if word != "describe" && strings.Join(titles, " ") != name && strings.Join(titles, "/") != name {
			continue
		}
		depth := 0
		for k := call; k < len(source); k++ {
			if end := skipSpan(spans, k); end != k {
				k = end - 1
				continue
			}
			if source[k] == '(' {
				depth++
			}
			if source[k] == ')' {
				depth--
				if depth == 0 {
					if word == "describe" {
						parents = append(parents, ancestor{literal, k})
						break
					}
					prefix := strings.TrimRight(source[:start], " \t")
					lines := strings.Split(prefix, "\n")
					promise := commentPromise(lines[:len(lines)-1], "//")
					return source[call : k+1], promise
				}
			}
		}
	}
	return "", ""
}

// skipSpan returns the end of the string, template, comment or regular expression span that starts
// at or contains pos, or pos itself when pos is code. The spans come from the surface lexer, which
// knows regular expressions and nested template literals; quotedEnd and commentEnd do not.
func skipSpan(spans []surface.JSSpan, pos int) int {
	i := sort.Search(len(spans), func(i int) bool { return spans[i].End > pos })
	if i < len(spans) && spans[i].Start <= pos {
		return spans[i].End
	}
	return pos
}
