// Package impact lists what depends on the code a change touched, so a sweep probes the callers nobody named before
// it runs out of budget on the changed file itself. A change to a shared helper reaches every caller; the ones the
// diff did not touch are where an unrequested behaviour change hides.
package impact

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// Symbol is a function or method, named where it is defined.
type Symbol struct {
	Name string `json:"name"`
	File string `json:"file"`
	Line int    `json:"line"`
}

// Dependant is a symbol that calls a changed one.
type Dependant struct {
	Symbol    string `json:"symbol"`
	File      string `json:"file"`
	Line      int    `json:"line"`
	Of        string `json:"of"`        // the changed symbol it depends on
	Unchanged bool   `json:"unchanged"` // the diff did not touch it, so nobody reviewed it for this change
	Public    bool   `json:"public"`    // it is exported, or it sits on a command or route surface
	Checked   bool   `json:"checked"`
}

// Report is the impact of one change.
type Report struct {
	Source     string      `json:"source"`
	Changed    []string    `json:"changed"`
	Dependants []Dependant `json:"dependants"`
	// Errors names each symbol whose callers could not be listed: the list above is incomplete, never all-clear.
	Errors []string `json:"errors,omitempty"`
}

// Deps are the process boundaries: Git runs one git command in the repository, and Callers asks a dependency graph for
// the callers of a symbol. Callers is nil when the project has no graph, and the text search is used instead.
type Deps struct {
	Git     func(args ...string) (string, error)
	Callers func(symbol string) ([]Symbol, error)
	// Concurrency bounds how many Callers queries run in parallel; <= 0 defaults to min(runtime.NumCPU(), 8).
	Concurrency int
}

// definition matches the line that starts a function or method in the languages the harness supports.
var definition = map[string]*regexp.Regexp{
	".go":  regexp.MustCompile(`^func\s+(?:\([^)]*\)\s*)?([A-Za-z_]\w*)\s*[\[(]`),
	".js":  regexp.MustCompile(`^\s*(?:export\s+)?(?:default\s+)?(?:async\s+)?(?:function\s*\*?\s*([A-Za-z_$][\w$]*)|(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*=\s*(?:async\s*)?(?:function|\([^)]*\)\s*=>|[A-Za-z_$][\w$]*\s*=>))`),
	".py":  regexp.MustCompile(`^\s*(?:async\s+)?def\s+([A-Za-z_]\w*)\s*\(`),
	".ts":  nil, // filled below: the JavaScript pattern
	".mjs": nil,
	".cjs": nil,
	".jsx": nil,
	".tsx": nil,
}

func init() {
	for _, ext := range []string{".ts", ".mjs", ".cjs", ".jsx", ".tsx"} {
		definition[ext] = definition[".js"]
	}
}

func isSource(path string) bool {
	_, ok := definition[filepath.Ext(path)]
	return ok && !isTest(path)
}

// isTest reports a test file: its callers are checks, not the behaviour a change can break.
func isTest(path string) bool {
	base := filepath.Base(path)
	return strings.HasSuffix(base, "_test.go") || strings.Contains(base, ".test.") || strings.Contains(base, ".spec.") ||
		strings.HasPrefix(base, "test_") || strings.Contains(filepath.ToSlash(path), "/tests/") || strings.HasPrefix(filepath.ToSlash(path), "tests/")
}

// enclosing names the symbol whose definition is the nearest one at or above line (1-based) of a file's lines, when
// the line is still inside that definition: a line after the function closed (a table, a type, a top-level
// statement) belongs to no function.
func enclosing(path string, lines []string, line int) (string, int) {
	re := definition[filepath.Ext(path)]
	if re == nil {
		return "", 0
	}
	for i := min(line, len(lines)) - 1; i >= 0; i-- {
		if m := re.FindStringSubmatch(lines[i]); m != nil {
			for _, g := range m[1:] {
				if g != "" {
					if !inside(path, lines, i, line-1) {
						return "", 0
					}
					return g, i + 1
				}
			}
		}
	}
	return "", 0
}

var (
	quoted  = regexp.MustCompile("\"(?:\\\\.|[^\"\\\\])*\"|'(?:\\\\.|[^'\\\\])*'|`[^`]*`")
	comment = regexp.MustCompile(`//.*$|#.*$`)
)

// inside reports whether line at (0-based) still belongs to the definition starting at def: by indentation for
// Python, by braces for the others. A definition that opened no brace before the line is a one-liner or a
// declaration in progress, and its first line counts as inside.
func inside(path string, lines []string, def, at int) bool {
	if at == def {
		return true
	}
	if filepath.Ext(path) == ".py" {
		indent := len(lines[def]) - len(strings.TrimLeft(lines[def], " \t"))
		for i := def + 1; i <= at && i < len(lines); i++ {
			if strings.TrimSpace(lines[i]) == "" {
				continue
			}
			if len(lines[i])-len(strings.TrimLeft(lines[i], " \t")) <= indent {
				return false
			}
		}
		return true
	}
	depth, opened := 0, false
	for i := def; i < at && i < len(lines); i++ {
		text := comment.ReplaceAllString(quoted.ReplaceAllString(lines[i], `""`), "")
		for _, r := range text {
			switch r {
			case '{':
				depth++
				opened = true
			case '}':
				depth--
			}
		}
		if opened && depth <= 0 {
			return false
		}
	}
	return true
}

var hunk = regexp.MustCompile(`^@@ -\d+(?:,\d+)? \+(\d+)(?:,(\d+))? @@`)

// Changed reads the symbols the change touches against base: every source line the diff adds or removes, named by
// the definition around it in the current file.
func Changed(root, base string, d Deps) ([]Symbol, error) {
	out, err := d.Git("diff", "-U0", "--no-color", "--no-ext-diff", base, "--")
	if err != nil {
		return nil, fmt.Errorf("git diff %s: %v", base, err)
	}
	seen := map[string]bool{}
	var symbols []Symbol
	var file string
	var lines []string
	sc := bufio.NewScanner(strings.NewReader(out))
	sc.Buffer(make([]byte, 1<<16), 1<<24)
	for sc.Scan() {
		text := sc.Text()
		switch {
		case strings.HasPrefix(text, "+++ "):
			file, lines = "", nil
			if path := strings.TrimPrefix(text, "+++ b/"); path != text && isSource(path) {
				file = path
				raw, _ := os.ReadFile(filepath.Join(root, path))
				lines = strings.Split(string(raw), "\n")
			}
		case file != "" && strings.HasPrefix(text, "@@"):
			m := hunk.FindStringSubmatch(text)
			if m == nil {
				continue
			}
			start, _ := strconv.Atoi(m[1])
			count := 1
			if m[2] != "" {
				count, _ = strconv.Atoi(m[2])
			}
			for line := start; line < start+max(count, 1); line++ {
				name, at := enclosing(file, lines, line)
				if name != "" && !seen[file+"\x00"+name] {
					seen[file+"\x00"+name] = true
					symbols = append(symbols, Symbol{Name: name, File: file, Line: at})
				}
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	// A new file the change has not committed yet is invisible to the diff, yet all of it is the change.
	untracked, _ := d.Git("ls-files", "--others", "--exclude-standard")
	for _, path := range strings.Split(strings.TrimSpace(untracked), "\n") {
		if path == "" || !isSource(path) {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(root, path))
		if err != nil {
			continue
		}
		lines := strings.Split(string(raw), "\n")
		re := definition[filepath.Ext(path)]
		for i, l := range lines {
			if m := re.FindStringSubmatch(l); m != nil {
				for _, g := range m[1:] {
					if g != "" && !seen[path+"\x00"+g] {
						seen[path+"\x00"+g] = true
						symbols = append(symbols, Symbol{Name: g, File: path, Line: i + 1})
						break
					}
				}
			}
		}
	}
	return symbols, nil
}

// TextCallers is the fallback dependency source: every tracked source file that names the symbol as a whole word,
// attributed to the definition around the mention. A mention outside any definition (an import) and the symbol's
// own definition are not callers.
func TextCallers(root string, changed Symbol, d Deps) ([]Symbol, error) {
	symbol := changed.Name
	out, err := d.Git("grep", "--untracked", "-n", "-w", "-I", "--no-color", "-e", symbol, "--")
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		return nil, nil // git grep's "no match"
	case err != nil:
		return nil, fmt.Errorf("git grep %s: %v", symbol, err)
	}
	cache := map[string][]string{}
	seen := map[string]bool{}
	var callers []Symbol
	for _, hit := range strings.Split(strings.TrimSpace(out), "\n") {
		path, rest, ok := strings.Cut(hit, ":")
		if !ok || !isSource(path) {
			continue
		}
		num, text, _ := strings.Cut(rest, ":")
		// A mention inside a comment or a string calls nothing.
		code := comment.ReplaceAllString(quoted.ReplaceAllString(text, `""`), "")
		if !regexp.MustCompile(`\b`+regexp.QuoteMeta(symbol)+`\b`).MatchString(code) || !canReach(root, changed, path, code) {
			continue
		}
		line, err := strconv.Atoi(num)
		if err != nil {
			continue
		}
		lines, ok := cache[path]
		if !ok {
			raw, _ := os.ReadFile(filepath.Join(root, path))
			lines = strings.Split(string(raw), "\n")
			cache[path] = lines
		}
		name, at := enclosing(path, lines, line)
		if name == "" || name == symbol || seen[path+"\x00"+name] {
			continue
		}
		seen[path+"\x00"+name] = true
		callers = append(callers, Symbol{Name: name, File: path, Line: at})
	}
	return callers, nil
}

// canReach reports whether the mention on text, in path, can be a call of the changed symbol, which a whole-word
// match cannot tell. Go code reaches it only from the same module; from another package an exported name is written
// qualified by its package (pkg.Name) and an unexported one is out of reach. JavaScript and Python code reach it only
// from the same project (the nearest package.json or pyproject.toml) and from a file that imports the name.
func canReach(root string, changed Symbol, path, text string) bool {
	if path == changed.File {
		return true
	}
	if filepath.Ext(changed.File) == ".go" {
		if filepath.Ext(path) != ".go" || project(root, path, "go.mod") != project(root, changed.File, "go.mod") {
			return false
		}
		if filepath.Dir(path) == filepath.Dir(changed.File) {
			return true
		}
		r := []rune(changed.Name)
		pkg := packageName(filepath.Join(root, changed.File))
		return unicode.IsUpper(r[0]) && pkg != "" && regexp.MustCompile(`\b`+regexp.QuoteMeta(pkg)+`\.`+regexp.QuoteMeta(changed.Name)+`\b`).MatchString(text)
	}
	marker := "package.json"
	if filepath.Ext(changed.File) == ".py" {
		marker = "pyproject.toml"
	}
	if project(root, path, marker) != project(root, changed.File, marker) {
		return false
	}
	raw, err := os.ReadFile(filepath.Join(root, path))
	if err != nil {
		return false
	}
	importing := regexp.MustCompile(`(?m)^\s*(?:import\b|from\b|.*\brequire\s*\().*\b` + regexp.QuoteMeta(changed.Name) + `\b`)
	return importing.Match(raw)
}

// project is the directory of the nearest marker file (go.mod, package.json) above path, relative to root; "" is the
// repository's own.
func project(root, path, marker string) string {
	for dir := filepath.Dir(path); dir != "." && dir != "/" && dir != ""; dir = filepath.Dir(dir) {
		if _, err := os.Stat(filepath.Join(root, dir, marker)); err == nil {
			return dir
		}
	}
	return ""
}

var packageClause = regexp.MustCompile(`(?m)^package\s+(\w+)`)

// packageName is the Go package a file declares.
func packageName(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	if m := packageClause.FindSubmatch(raw); m != nil {
		return string(m[1])
	}
	return ""
}

// Build lists the dependants of every changed symbol, unchanged callers first, then public ones, then by place.
func Build(root string, changed []Symbol, checked map[string]bool, d Deps) Report {
	r := Report{Source: "codegraph: callers from the project's index"}
	if d.Callers == nil {
		r.Source = "text search (no CodeGraph index): a whole-word match can name a caller that only mentions the symbol"
	}
	touched := map[string]bool{}
	named := map[string]bool{}
	for _, s := range changed {
		touched[s.File+"\x00"+s.Name] = true
		if !named[s.Name] {
			named[s.Name] = true
			r.Changed = append(r.Changed, s.Name)
		}
	}
	// Every lookup runs in a bounded pool: one CodeGraph query per distinct name (two files can change homonyms), and
	// the text search a failed or absent index falls back to. The report is then assembled in changed order, so the
	// output never depends on which lookup finished first.
	type lookup struct {
		callers []Symbol
		cgErr   error // the CodeGraph query failed, so the text search answered
		textErr error // the text search failed too: the callers could not be listed
	}
	results := make([]lookup, len(changed))
	type cgAnswer struct {
		once    sync.Once
		callers []Symbol
		err     error
	}
	byName := map[string]*cgAnswer{}
	for _, s := range changed {
		if byName[s.Name] == nil {
			byName[s.Name] = &cgAnswer{}
		}
	}
	workers := d.Concurrency
	if workers <= 0 {
		workers = min(runtime.NumCPU(), 8)
	}
	workers = min(workers, len(changed))
	jobs := make(chan int, len(changed))
	for i := range changed {
		jobs <- i
	}
	close(jobs)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				s := changed[i]
				var res lookup
				if d.Callers != nil {
					a := byName[s.Name]
					a.once.Do(func() { a.callers, a.err = d.Callers(s.Name) })
					res.callers, res.cgErr = a.callers, a.err
				}
				if d.Callers == nil || res.cgErr != nil {
					res.callers, res.textErr = TextCallers(root, s, d)
				}
				results[i] = res
			}
		}()
	}
	wg.Wait()
	seen := map[string]bool{}
	for i, s := range changed {
		res := results[i]
		if res.cgErr != nil {
			r.Source = fmt.Sprintf("text search (CodeGraph failed: %v): a whole-word match can name a caller that only mentions the symbol", res.cgErr)
		}
		if res.textErr != nil {
			r.Errors = append(r.Errors, fmt.Sprintf("the callers of %s could not be listed: %v", s.Name, res.textErr))
		}
		for _, c := range res.callers {
			if isTest(c.File) || seen[c.File+"\x00"+c.Name+"\x00"+s.Name] {
				continue
			}
			seen[c.File+"\x00"+c.Name+"\x00"+s.Name] = true
			r.Dependants = append(r.Dependants, Dependant{
				Symbol: c.Name, File: c.File, Line: c.Line, Of: s.Name,
				Unchanged: !touched[c.File+"\x00"+c.Name], Public: public(c),
			})
		}
	}
	// A checked entry names one dependant as path:name; a bare name marks a dependant only when no other one shares
	// it, so a homonym nobody probed is never reported checked.
	count := map[string]int{}
	callers := map[string]bool{}
	for _, d := range r.Dependants {
		if !callers[d.File+"\x00"+d.Symbol] {
			callers[d.File+"\x00"+d.Symbol] = true
			count[d.Symbol]++
		}
	}
	for i, d := range r.Dependants {
		r.Dependants[i].Checked = checked[d.File+":"+d.Symbol] || (checked[d.Symbol] && count[d.Symbol] == 1)
	}
	sort.SliceStable(r.Dependants, func(i, j int) bool {
		a, b := r.Dependants[i], r.Dependants[j]
		if a.Unchanged != b.Unchanged {
			return a.Unchanged
		}
		if a.Public != b.Public {
			return a.Public
		}
		if a.File != b.File {
			return a.File < b.File
		}
		return a.Line < b.Line
	})
	return r
}

// public reports a symbol other code or users reach directly: an exported Go name, an exported JavaScript function,
// or anything under a command or route directory.
func public(s Symbol) bool {
	path := filepath.ToSlash(s.File)
	for _, surface := range []string{"cmd/", "routes/", "bin/", "api/"} {
		if strings.HasPrefix(path, surface) || strings.Contains(path, "/"+surface) {
			return true
		}
	}
	if filepath.Ext(path) == ".go" {
		r := []rune(s.Name)
		return len(r) > 0 && unicode.IsUpper(r[0])
	}
	return false
}

// CodeGraphCallers parses `codegraph callers --json`: the callers of every definition the symbol names.
func CodeGraphCallers(raw []byte) ([]Symbol, error) {
	var doc struct {
		Definitions []struct {
			Callers []struct {
				Name      string `json:"name"`
				FilePath  string `json:"filePath"`
				StartLine int    `json:"startLine"`
			} `json:"callers"`
		} `json:"definitions"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("codegraph callers: %v", err)
	}
	var out []Symbol
	for _, def := range doc.Definitions {
		for _, c := range def.Callers {
			out = append(out, Symbol{Name: c.Name, File: c.FilePath, Line: c.StartLine})
		}
	}
	return out, nil
}

// Exit is the status a report carries: 2 when some callers could not be listed, else 1 while any dependant is
// unchecked, else 0.
func Exit(r Report) int {
	if len(r.Errors) > 0 {
		return 2
	}
	for _, d := range r.Dependants {
		if !d.Checked {
			return 1
		}
	}
	return 0
}
