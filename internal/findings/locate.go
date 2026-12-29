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
			parts := strings.Split(name[i+1:], "/")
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
			var fn *ast.FuncDecl
			if at, method := suiteMethod(root, filepath.Dir(file), parts); method != "" {
				if at == filepath.Clean(file) {
					fn = declNamed(tree, method, true)
				}
			} else {
				fn = declNamed(tree, parts[0], false)
			}
			if fn != nil && fn.Body != nil {
				body = source[fs.Position(fn.Body.Pos()).Offset:fs.Position(fn.Body.End()).Offset]
				if fn.Doc != nil {
					promise = first(fn.Doc.Text())
				}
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
		case jsFile(file):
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

// declNamed is the file's function of that name: a method when receiver is set, a plain function otherwise.
func declNamed(tree *ast.File, name string, receiver bool) *ast.FuncDecl {
	for _, decl := range tree.Decls {
		if f, ok := decl.(*ast.FuncDecl); ok && f.Name.Name == name && (f.Recv != nil) == receiver {
			return f
		}
	}
	return nil
}

// suiteMethod finds the method a subtest name runs, and the file of its package that holds it (#864). The method
// is the witness, not the function that runs the suite, unless that function writes the subtest out itself. Of two
// suites with the method, the one whose type the function names is it; when that does not decide, neither is.
func suiteMethod(root, dir string, parts []string) (file, method string) {
	if len(parts) < 2 {
		return "", ""
	}
	paths, _ := filepath.Glob(filepath.Join(root, dir, "*_test.go"))
	var runner *ast.FuncDecl
	var trees []*ast.File
	var files []string
	for _, path := range paths {
		tree, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		rel, relErr := filepath.Rel(root, path)
		if err != nil || relErr != nil {
			continue
		}
		trees, files = append(trees, tree), append(files, rel)
		if f := declNamed(tree, parts[0], false); f != nil {
			runner = f
		}
	}
	if runner == nil || runner.Body == nil {
		return "", ""
	}
	named := map[string]bool{}
	ast.Inspect(runner.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Ident:
			named[n.Name] = true
		case *ast.SelectorExpr:
			named["."+n.Sel.Name] = true
		case *ast.BasicLit:
			named[n.Value] = true
		}
		return true
	})
	for _, part := range parts[1:] {
		if named[strconv.Quote(part)] && !named["."+part] {
			return "", ""
		}
		var all, typed []string
		for i, tree := range trees {
			for _, decl := range tree.Decls {
				f, ok := decl.(*ast.FuncDecl)
				if !ok || f.Recv == nil || f.Name.Name != part || !strings.HasPrefix(part, "Test") || f.Type.Results != nil {
					continue
				}
				all = append(all, files[i])
				if named[receiverType(f)] {
					typed = append(typed, files[i])
				}
			}
		}
		if len(typed) == 1 {
			return typed[0], part
		}
		if len(typed) == 0 && len(all) == 1 {
			return all[0], part
		}
	}
	return "", ""
}

func receiverType(f *ast.FuncDecl) string {
	expr := f.Recv.List[0].Type
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	if generic, ok := expr.(*ast.IndexExpr); ok {
		expr = generic.X
	}
	if ident, ok := expr.(*ast.Ident); ok {
		return ident.Name
	}
	return ""
}

// unwritten says what keeps a name a runner reported from having a body to pin, where its shape shows it.
func unwritten(root, name, suite string, files []string) string {
	if file, rest, ok := strings.Cut(name, "::"); ok && strings.HasSuffix(file, ".py") {
		parts := strings.Split(rest, "::")
		if len(parts) < 2 {
			return ""
		}
		test, _, _ := strings.Cut(parts[len(parts)-1], "[")
		return fmt.Sprintf(" (no `def %s` is written in class %s of %s: a test inherited from a base class, or made at run time, cannot be recorded)", test, parts[len(parts)-2], file)
	}
	if !strings.HasPrefix(suite, "cargo ") {
		return ""
	}
	test := name[strings.LastIndex(name, ":")+1:]
	declared := regexp.MustCompile(`\bfn\s+` + regexp.QuoteMeta(test) + `\b`)
	for _, file := range files {
		if body, err := os.ReadFile(filepath.Join(root, file)); err == nil && declared.Match(body) {
			return ""
		}
	}
	return fmt.Sprintf(" (no `fn %s` is written in a changed test file: a test made by a macro, or declared elsewhere, cannot be recorded)", test)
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
	for _, file := range repoFiles(root) {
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

// repoFiles lists the repository's own files, without the dependencies it installed.
func repoFiles(root string) []string {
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
	return files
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

// nodeAncestor is one describe call whose body still holds the scan position: its name and the
// position of its closing paren.
type nodeAncestor struct {
	name string
	end  int
}

// nodeTitles prunes the describe parents whose call ended before pos and returns the surviving
// stack plus the full title a call carries: the parent names and its own literal.
func nodeTitles(parents []nodeAncestor, pos int, literal string) ([]nodeAncestor, []string) {
	for len(parents) > 0 && parents[len(parents)-1].end < pos {
		parents = parents[:len(parents)-1]
	}
	var titles []string
	for _, p := range parents {
		titles = append(titles, p.name)
	}
	return parents, append(titles, literal)
}

// nodeNameMatches reports whether the full title a call carries is the requested test name, joined
// by a space or by a slash.
func nodeNameMatches(titles []string, name string) bool {
	return strings.Join(titles, " ") == name || strings.Join(titles, "/") == name
}

// nodeCalls visits every test and it call with its full title, until visit answers true.
func nodeCalls(source string, visit func(titles []string, start, call int) bool) {
	var parents []nodeAncestor
	var titles []string
	spans := surface.JSSkipSpans(source)
	for i := 0; i < len(source); {
		if end := skipSpan(spans, i); end != i {
			i = end
			continue
		}
		word, call, literal, next, ok := nodeCallAt(source, spans, i)
		if !ok {
			i = next
			continue
		}
		parents, titles = nodeTitles(parents, i, literal)
		if word == "describe" {
			if end, found := nodeCallEnd(source, spans, call); found {
				parents = append(parents, nodeAncestor{literal, end})
			}
		} else if visit(titles, i, call) {
			return
		}
		i = next
	}
}

func nodeBody(source, name string) (body, promise string) {
	spans := surface.JSSkipSpans(source)
	nodeCalls(source, func(titles []string, start, call int) bool {
		if !nodeNameMatches(titles, name) {
			return false
		}
		end, found := nodeCallEnd(source, spans, call)
		if !found {
			return false
		}
		lines := strings.Split(strings.TrimRight(source[:start], " \t"), "\n")
		body, promise = source[call:end+1], commentPromise(lines[:len(lines)-1], "//")
		return true
	})
	return body, promise
}

// nodeCallAt reads the test, it or describe call opening at pos: the keyword, the position of its
// open paren, the decoded name literal and the position the outer scan resumes at. ok is false when
// pos does not open such a call; next is then one char further when pos is not an identifier start
// and past the word otherwise, which is where the old single-function scan continued from.
func nodeCallAt(source string, spans []surface.JSSpan, pos int) (word string, call int, literal string, next int, ok bool) {
	next = pos + 1
	if !isNodeIdentStart(source[pos]) {
		return "", 0, "", next, false
	}
	start := pos
	i := pos + 1
	for i < len(source) && isNodeIdentPart(source[i]) {
		i++
	}
	next = i
	word = source[start:i]
	if word != "test" && word != "it" && word != "describe" {
		return "", 0, "", next, false
	}
	j := skipNodeSpace(source, i)
	// A modifier belongs to the call, not to a different word: test.only, it.skip and describe.todo are the
	// calls the TAP report names, so the literal after the modifier is the test's name.
	if j < len(source) && source[j] == '.' {
		k := j + 1
		for k < len(source) && isNodeIdentPart(source[k]) {
			k++
		}
		switch source[j+1 : k] {
		case "only", "skip", "todo":
			j = skipNodeSpace(source, k)
		default:
			return "", 0, "", next, false
		}
	}
	if j >= len(source) || source[j] != '(' {
		return "", 0, "", next, false
	}
	call = j
	j = skipNodeSpace(source, j+1)
	if j >= len(source) || (source[j] != '\'' && source[j] != '"' && source[j] != '`') {
		return "", 0, "", next, false
	}
	end := skipSpan(spans, j)
	if end <= j+1 {
		return "", 0, "", next, false
	}
	return word, call, decodeNodeLiteral(source[j+1:end-1], source[j]), next, true
}

// nodeCallEnd finds the paren closing the call opened at call, skipping the literal and comment
// spans so parens inside strings, templates, comments and regular expressions never unbalance the
// count. found is false when the call never closes before the end of the source.
func nodeCallEnd(source string, spans []surface.JSSpan, call int) (end int, found bool) {
	depth := 0
	for k := call; k < len(source); k++ {
		if e := skipSpan(spans, k); e != k {
			k = e - 1
			continue
		}
		if source[k] == '(' {
			depth++
		}
		if source[k] == ')' {
			depth--
			if depth == 0 {
				return k, true
			}
		}
	}
	return 0, false
}

// decodeNodeLiteral unquotes a JavaScript name literal: escapes that do not decode leave the raw
// text in place.
func decodeNodeLiteral(literal string, quote byte) string {
	var decoded strings.Builder
	for remaining := literal; remaining != ""; {
		value, _, tail, err := strconv.UnquoteChar(remaining, quote)
		if err != nil {
			break
		}
		decoded.WriteRune(value)
		remaining = tail
	}
	if decoded.Len() > 0 {
		return decoded.String()
	}
	return literal
}

func skipNodeSpace(source string, j int) int {
	for j < len(source) && strings.ContainsRune(" \t\r\n", rune(source[j])) {
		j++
	}
	return j
}

func isNodeIdentStart(c byte) bool {
	return c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isNodeIdentPart(c byte) bool {
	return isNodeIdentStart(c) || (c >= '0' && c <= '9')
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
