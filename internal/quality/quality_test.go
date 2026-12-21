package quality

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// repo writes a small tree and answers git with the hunks the test declares, so the probe's decisions
// are tested without a repository: what counts as the change is the input, not the fixture.
type repo struct {
	dir       string
	files     map[string]string
	baseFiles map[string]string
	dmFiles   []string
	hunks     map[string]string
	status    string
	base      string
}

func (r *repo) deps() Deps {
	return Deps{
		Git: func(dir string, args ...string) (string, error) {
			switch args[0] {
			case "rev-parse":
				return r.dir + "\n", nil
			case "status":
				return r.status, nil
			case "show":
				if len(args) >= 2 {
					if idx := strings.IndexByte(args[1], ':'); idx >= 0 {
						p := args[1][idx+1:]
						if body, ok := r.baseFiles[p]; ok {
							return body, nil
						}
					}
				}
				return "", errors.New("not found in base")
			case "diff":
				joined := strings.Join(args, " ")
				if strings.Contains(joined, "--diff-filter=DM") {
					return strings.Join(r.dmFiles, "\n"), nil
				}
				if strings.Contains(joined, "--name-only") {
					names := make([]string, 0, len(r.files))
					for name := range r.files {
						names = append(names, name)
					}
					return strings.Join(names, "\n"), nil
				}
				if len(r.hunks) > 0 {
					names := make([]string, 0, len(r.hunks))
					for name := range r.hunks {
						names = append(names, name)
					}
					sort.Strings(names)
					var joined strings.Builder
					for _, name := range names {
						joined.WriteString(r.hunks[name])
					}
					return joined.String(), nil
				}
				return "", nil
			}
			return "", nil
		},
		ReadFile: func(path string) ([]byte, error) {
			rel, _ := filepath.Rel(r.dir, path)
			if body, ok := r.files[filepath.ToSlash(rel)]; ok {
				return []byte(body), nil
			}
			return os.ReadFile(path)
		},
	}
}

func newRepo(t *testing.T, files map[string]string) *repo {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		full := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return &repo{dir: dir, files: files, hunks: map[string]string{}}
}

// The complexity rule follows the change: a sprawling function nobody touched is not this change's
// problem, and reporting it is how a tool becomes noise nobody runs twice.
func TestComplexityCountsOnlyWhatTheChangeTouches(t *testing.T) {
	body := "package p\n\nfunc simple() int {\n\treturn 1\n}\n\n" + sprawlingGoFunc + "\n"
	body += "\nvar _ = []any{simple, sprawling}\n"
	r := newRepo(t, map[string]string{"p/p.go": body})
	r.base = "main"
	// The change touches the simple function only (lines 3-5).
	r.hunks["p/p.go"] = "diff --git a/p/p.go b/p/p.go\n--- a/p/p.go\n+++ b/p/p.go\n@@ -3,0 +3,1 @@\n+// touched\n"
	rep, err := Run(context.Background(), Options{Cwd: r.dir, Base: "main", MaxComplexity: 5, Deps: r.deps()})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(rep.Findings) != 0 {
		t.Fatalf("findings = %+v, want none: the complex function was not touched", rep.Findings)
	}

	// Now the change touches the sprawling body (lines 8-27).
	r.hunks["p/p.go"] = "diff --git a/p/p.go b/p/p.go\n--- a/p/p.go\n+++ b/p/p.go\n@@ -10,0 +10,1 @@\n+// touched\n"
	rep, err = Run(context.Background(), Options{Cwd: r.dir, Base: "main", MaxComplexity: 5, Deps: r.deps()})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(rep.Findings) != 1 || rep.Findings[0].Rule != RuleComplexity {
		t.Fatalf("findings = %+v, want one complexity finding for the touched function", rep.Findings)
	}
	if got := rep.Findings[0]; got.File != "p/p.go" || got.Line == 0 {
		t.Fatalf("finding = %+v, want the file and the function's line", got)
	}
}

// A block copied inside the change is duplication the author can still fix; the same block elsewhere in
// the repository is history, not a review comment.
func TestDuplicationCountsOnlyInsideTheChange(t *testing.T) {
	block := strings.Repeat("value := compute(input)\nstore(value)\n", 4)
	r := newRepo(t, map[string]string{"p/new.go": "package p\n\nfunc fresh() {\n" + block + block + "}\n\nvar _ = fresh\n"})
	r.status = "?? p/new.go\x00"
	rep, err := Run(context.Background(), Options{Cwd: r.dir, MaxComplexity: 99, DupWindow: 6, Deps: r.deps()})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(rep.Findings) != 1 || rep.Findings[0].Rule != RuleDuplication {
		t.Fatalf("findings = %+v, want one duplication finding in the new file", rep.Findings)
	}

	// The same duplicated block in a file the change did not touch is not reported.
	r2 := newRepo(t, map[string]string{"p/old.go": "package p\n\nfunc legacy() {\n" + block + block + "}\n\nvar _ = legacy\n"})
	r2.status = ""
	rep, err = Run(context.Background(), Options{Cwd: r2.dir, MaxComplexity: 99, DupWindow: 6, Deps: r2.deps()})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(rep.Findings) != 0 {
		t.Fatalf("findings = %+v, want none for a file outside the change", rep.Findings)
	}
}

// A non-Go source file is measured for file-length; complexity and function-length are truthfully noted
// as not checked for it yet. A change touching only non-source files has nothing measurable (ErrUnusable).
func TestNonSourceOnlyIsUnusableAndPythonGetsFileLength(t *testing.T) {
	r := newRepo(t, map[string]string{"docs/notes.md": "# notes\n"})
	r.status = "?? docs/notes.md\x00"
	_, err := Run(context.Background(), Options{Cwd: r.dir, Deps: r.deps()})
	if !errors.Is(err, ErrUnusable) || !strings.Contains(err.Error(), "not source") {
		t.Fatalf("err = %v, want an unusable probe when only non-source files changed", err)
	}

	// A Python file over the threshold gets a file-length finding and notes what wasn't checked.
	longPy := strings.Repeat("x = 1\n", 11)
	r2 := newRepo(t, map[string]string{"app/main.py": longPy})
	r2.status = "?? app/main.py\x00"
	rep, err := Run(context.Background(), Options{Cwd: r2.dir, MaxFileLines: 10, Deps: r2.deps()})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(rep.Findings) != 1 || rep.Findings[0].Rule != RuleFileLength {
		t.Fatalf("findings = %+v, want one file-length finding for python file", rep.Findings)
	}
	if got := rep.Findings[0]; got.File != "app/main.py" || got.Line != 1 {
		t.Fatalf("finding = %+v, want app/main.py:1", got)
	}
	foundNotChecked := false
	for _, note := range rep.NotChecked {
		if strings.Contains(note, "python") && strings.Contains(note, "complexity") {
			foundNotChecked = true
		}
	}
	if !foundNotChecked {
		t.Fatalf("not_checked = %+v, want a note that python complexity is not checked yet", rep.NotChecked)
	}
}

func makeGoFunc(name string, lines int) string {
	// Line 1: func header, line lines: closing brace, middle: lines-2 statements.
	var b strings.Builder
	b.WriteString("func ")
	b.WriteString(name)
	b.WriteString("() {\n")
	for i := 0; i < lines-2; i++ {
		b.WriteString("\t_ = 1\n")
	}
	b.WriteString("}\n")
	return b.String()
}

func TestFunctionLengthThresholdAndScope(t *testing.T) {
	// p.go layout:
	// 1: package p
	// 2: (blank)
	// 3..12: exact10 (10 lines)
	// 13: (blank)
	// 14..24: over11 (11 lines)
	// 25: (blank)
	// 26..40: untouched15 (15 lines)
	body := "package p\n\n" +
		makeGoFunc("exact10", 10) + "\n" +
		makeGoFunc("over11", 11) + "\n" +
		makeGoFunc("untouched15", 15) +
		"\nvar _ = []any{exact10, over11, untouched15}\n"

	r := newRepo(t, map[string]string{"p/p.go": body})
	// Touch exact10 (line 4) and over11 (line 15); do not touch untouched15 (lines 26..40).
	r.hunks["p/p.go"] = "diff --git a/p/p.go b/p/p.go\n--- a/p/p.go\n+++ b/p/p.go\n@@ -4,0 +4,1 @@\n+\t_ = 1\n@@ -15,0 +15,1 @@\n+\t_ = 1\n"
	rep, err := Run(context.Background(), Options{Cwd: r.dir, Base: "main", MaxComplexity: 99, DupWindow: 99, MaxFunctionLines: 10, Deps: r.deps()})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(rep.Findings) != 1 || rep.Findings[0].Rule != RuleFunctionLength {
		t.Fatalf("findings = %+v, want exactly one function-length finding (over11 only)", rep.Findings)
	}
	got := rep.Findings[0]
	if got.File != "p/p.go" || got.Line != 14 {
		t.Fatalf("finding = %+v, want p/p.go:14", got)
	}
	if !strings.Contains(got.Message, "over11") || !strings.Contains(got.Message, "11") || !strings.Contains(got.Message, "10") {
		t.Fatalf("message = %q, want function name, length 11, and max 10", got.Message)
	}
}

func TestFileLengthThresholdAndDeletionOnly(t *testing.T) {
	// Exactly at threshold (10 lines): not reported.
	exact := "package p\n" + strings.Repeat("var _ = 1\n", 9)
	r := newRepo(t, map[string]string{"p/exact.go": exact})
	r.status = "?? p/exact.go\x00"
	rep, err := Run(context.Background(), Options{Cwd: r.dir, MaxComplexity: 99, MaxFunctionLines: 99, MaxFileLines: 10, Deps: r.deps()})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(rep.Findings) != 0 {
		t.Fatalf("findings = %+v, want none for file at exact threshold", rep.Findings)
	}

	// One line over threshold (11 lines): reported at line 1.
	over := "package p\n" + strings.Repeat("var _ = 1\n", 10)
	r2 := newRepo(t, map[string]string{"p/over.go": over})
	r2.status = "?? p/over.go\x00"
	rep, err = Run(context.Background(), Options{Cwd: r2.dir, MaxComplexity: 99, MaxFunctionLines: 99, MaxFileLines: 10, Deps: r2.deps()})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(rep.Findings) != 1 || rep.Findings[0].Rule != RuleFileLength {
		t.Fatalf("findings = %+v, want one file-length finding", rep.Findings)
	}
	if got := rep.Findings[0]; got.File != "p/over.go" || got.Line != 1 {
		t.Fatalf("finding = %+v, want p/over.go:1", got)
	}

	// File over threshold, but change only deletes lines (+5,0): not reported.
	r3 := newRepo(t, map[string]string{"p/del.go": over})
	r3.hunks["p/del.go"] = "diff --git a/p/del.go b/p/del.go\n--- a/p/del.go\n+++ b/p/del.go\n@@ -5,2 +5,0 @@\n-var _ = 1\n-var _ = 1\n"
	rep, err = Run(context.Background(), Options{Cwd: r3.dir, Base: "main", MaxComplexity: 99, MaxFunctionLines: 99, MaxFileLines: 10, Deps: r3.deps()})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(rep.Findings) != 0 {
		t.Fatalf("findings = %+v, want none when change only deletes lines", rep.Findings)
	}
}

// Nothing changed means nothing to probe, which is quiet rather than unusable.
func TestNoChangedFilesIsQuiet(t *testing.T) {
	r := newRepo(t, map[string]string{"p/p.go": "package p\n"})
	r.status = ""
	rep, err := Run(context.Background(), Options{Cwd: r.dir, Deps: r.deps()})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(rep.Measured) != 0 || len(rep.Findings) != 0 {
		t.Fatalf("report = %+v, want an empty probe", rep)
	}
}

func makeJSFunc(name string, headerExtra []string, totalLines int) string {
	var b strings.Builder
	b.WriteString("function ")
	b.WriteString(name)
	b.WriteString("() {\n")
	for _, line := range headerExtra {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	bodyLines := totalLines - 2 - len(headerExtra)
	for i := 0; i < bodyLines; i++ {
		b.WriteString("  let v")
		b.WriteByte(byte('0' + i))
		b.WriteString(" = 1;\n")
	}
	b.WriteString("}\n")
	return b.String()
}

func TestHeuristicFunctionLengthJS(t *testing.T) {
	// Braces inside strings and comments must not break function boundary detection.
	exactTen := makeJSFunc("exactTen", []string{`  const s = "{";`, `  // } not a close brace`, `  /* } still not a close brace */`}, 10)
	overEleven := makeJSFunc("overEleven", []string{`  const s = "{{{";`, `  // }}}`}, 11)
	untouchedLong := makeJSFunc("untouchedLong", nil, 14)
	body := exactTen + "\n" + overEleven + "\n" + untouchedLong

	r := newRepo(t, map[string]string{"web/app.js": body})
	// Touch exactTen (line 5) and overEleven (line 15); do not touch untouchedLong (starts at line 24).
	r.hunks["web/app.js"] = "diff --git a/web/app.js b/web/app.js\n--- a/web/app.js\n+++ b/web/app.js\n@@ -5,0 +5,1 @@\n+  let x = 1;\n@@ -15,0 +15,1 @@\n+  let x = 1;\n"
	rep, err := Run(context.Background(), Options{Cwd: r.dir, Base: "main", MaxFunctionLines: 10, DupWindow: 99, Deps: r.deps()})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(rep.Findings) != 1 || rep.Findings[0].Rule != RuleFunctionLength {
		t.Fatalf("findings = %+v, want one function-length finding for overEleven only", rep.Findings)
	}
	got := rep.Findings[0]
	if got.File != "web/app.js" || got.Line != 12 {
		t.Fatalf("finding = %+v, want web/app.js:12", got)
	}
	if !got.Heuristic {
		t.Fatalf("finding = %+v, want Heuristic=true for non-Go function-length", got)
	}
	if !strings.Contains(got.Message, "overEleven") || !strings.Contains(got.Message, "heuristic") {
		t.Fatalf("message = %q, want function name and heuristic marker", got.Message)
	}
}

func TestHeuristicFunctionLengthPython(t *testing.T) {
	body := `def exact_five():
    a = 1
    b = 2
    c = 3
    return a + b + c

def over_six():
    a = 1
    b = 2
    c = 3
    d = 4
    return a + b + c + d

def untouched_long():
    a = 1
    b = 2
    c = 3
    d = 4
    e = 5
    f = 6
    return a + b + c + d + e + f
`
	r := newRepo(t, map[string]string{"app/util.py": body})
	// Touch exact_five (line 2) and over_six (line 8); leave untouched_long untouched.
	r.hunks["app/util.py"] = "diff --git a/app/util.py b/app/util.py\n--- a/app/util.py\n+++ b/app/util.py\n@@ -2,0 +2,1 @@\n+    a = 1\n@@ -8,0 +8,1 @@\n+    a = 1\n"
	rep, err := Run(context.Background(), Options{Cwd: r.dir, Base: "main", MaxFunctionLines: 5, DupWindow: 99, Deps: r.deps()})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(rep.Findings) != 1 || rep.Findings[0].Rule != RuleFunctionLength {
		t.Fatalf("findings = %+v, want one function-length finding for over_six only", rep.Findings)
	}
	got := rep.Findings[0]
	if got.File != "app/util.py" || got.Line != 7 || !got.Heuristic {
		t.Fatalf("finding = %+v, want app/util.py:7 with Heuristic=true", got)
	}
}

func TestHeuristicFunctionLengthRust(t *testing.T) {
	body := `fn short_fn() {
    let x = 1;
}

fn long_fn() {
    let a = 1;
    let b = 2;
    let c = 3;
    let d = 4;
    let e = 5;
}
`
	r := newRepo(t, map[string]string{"src/lib.rs": body})
	r.status = "?? src/lib.rs\x00"
	rep, err := Run(context.Background(), Options{Cwd: r.dir, MaxFunctionLines: 5, DupWindow: 99, Deps: r.deps()})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(rep.Findings) != 1 || rep.Findings[0].Rule != RuleFunctionLength {
		t.Fatalf("findings = %+v, want one function-length finding for long_fn", rep.Findings)
	}
	if got := rep.Findings[0]; got.File != "src/lib.rs" || got.Line != 5 || !got.Heuristic {
		t.Fatalf("finding = %+v, want src/lib.rs:5 with Heuristic=true", got)
	}
}

func TestDuplicationNonGoLanguages(t *testing.T) {
	pyBlock := strings.Repeat("value = compute(input)\nstore(value)\n", 3)
	rPy := newRepo(t, map[string]string{"app/dup.py": "def run():\n" + pyBlock + "\n" + pyBlock})
	rPy.status = "?? app/dup.py\x00"
	repPy, err := Run(context.Background(), Options{Cwd: rPy.dir, MaxFunctionLines: 99, DupWindow: 6, Deps: rPy.deps()})
	if err != nil {
		t.Fatalf("run py: %v", err)
	}
	if len(repPy.Findings) != 1 || repPy.Findings[0].Rule != RuleDuplication {
		t.Fatalf("py findings = %+v, want one duplication finding", repPy.Findings)
	}

	jsBlock := strings.Repeat("const value = compute(input);\nstore(value);\n", 3)
	rJS := newRepo(t, map[string]string{"web/dup.js": "function run() {\n" + jsBlock + "\n" + jsBlock + "}\n"})
	rJS.status = "?? web/dup.js\x00"
	repJS, err := Run(context.Background(), Options{Cwd: rJS.dir, MaxFunctionLines: 99, DupWindow: 6, Deps: rJS.deps()})
	if err != nil {
		t.Fatalf("run js: %v", err)
	}
	if len(repJS.Findings) != 1 || repJS.Findings[0].Rule != RuleDuplication {
		t.Fatalf("js findings = %+v, want one duplication finding", repJS.Findings)
	}
}

const sprawlingGoFunc = `func sprawling(n int) int {
	total := 0
	for i := 0; i < n; i++ {
		if i%2 == 0 {
			if i%3 == 0 {
				total++
			}
			total++
		}
		switch n {
		case 1:
			total++
		case 2:
			total++
		}
	}
	if total > 3 && n > 2 || total < 0 {
		total = 0
	}
	return total
}`

func newMovedGoRepo(t *testing.T, movedFunc string) *repo {
	t.Helper()
	r := newRepo(t, map[string]string{
		"a.go": "package p\n\nfunc keep() int { return 1 }\n",
		"b.go": "package p\n\n" + movedFunc + "\n",
	})
	r.baseFiles = map[string]string{
		"a.go": "package p\n\nfunc keep() int { return 1 }\n\n" + sprawlingGoFunc + "\n",
	}
	r.dmFiles = []string{"a.go"}
	r.status = "?? b.go\x00"
	return r
}

func TestMovedGoFunctionNotReported(t *testing.T) {
	r := newMovedGoRepo(t, sprawlingGoFunc)
	rep, err := Run(context.Background(), Options{Cwd: r.dir, Base: "origin/main", MaxComplexity: 5, MaxFunctionLines: 5, DupWindow: 99, Deps: r.deps()})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	for _, f := range rep.Findings {
		if f.Rule == RuleComplexity || f.Rule == RuleFunctionLength {
			t.Fatalf("unexpected finding for unchanged moved Go function: %+v", f)
		}
	}
}

func TestMovedAndEditedGoFunctionReported(t *testing.T) {
	edited := strings.Replace(sprawlingGoFunc, "total := 0", "total := 1", 1)
	r := newMovedGoRepo(t, edited)
	rep, err := Run(context.Background(), Options{Cwd: r.dir, Base: "origin/main", MaxComplexity: 5, MaxFunctionLines: 5, DupWindow: 99, Deps: r.deps()})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	var gotComplexity, gotLength bool
	for _, f := range rep.Findings {
		if f.Rule == RuleComplexity {
			gotComplexity = true
		}
		if f.Rule == RuleFunctionLength {
			gotLength = true
		}
	}
	if !gotComplexity || !gotLength {
		t.Fatalf("findings = %+v, want both complexity and function-length for edited moved function", rep.Findings)
	}
}

func TestMovedHeuristicFunctionNotReported(t *testing.T) {
	jsFn := `function bigTask(x) {
  const a = x + 1;
  const b = a + 2;
  const c = b + 3;
  const d = c + 4;
  return d;
}`
	r := newRepo(t, map[string]string{
		"old.js": "function tiny() { return 1; }\n",
		"new.js": jsFn + "\n",
	})
	r.baseFiles = map[string]string{
		"old.js": "function tiny() { return 1; }\n\n" + jsFn + "\n",
	}
	r.dmFiles = []string{"old.js"}
	r.status = "?? new.js\x00"
	rep, err := Run(context.Background(), Options{Cwd: r.dir, Base: "origin/main", MaxFunctionLines: 5, DupWindow: 99, Deps: r.deps()})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	for _, f := range rep.Findings {
		if f.Rule == RuleFunctionLength {
			t.Fatalf("unexpected function-length finding for unchanged moved JS function: %+v", f)
		}
	}
}

func TestMovedPreexistingDuplicationNotReported(t *testing.T) {
	block := strings.Repeat("const value = compute(input);\nstore(value);\n", 3)
	// Pre-existing pair moved from old.js to new.js -> not reported.
	r := newRepo(t, map[string]string{
		"old.js": "function keep() { return 1; }\n",
		"new.js": "function run() {\n" + block + "\n" + block + "}\n",
	})
	r.baseFiles = map[string]string{
		"old.js": "function run() {\n" + block + "\n" + block + "}\n",
	}
	r.dmFiles = []string{"old.js"}
	r.status = "?? new.js\x00"
	rep, err := Run(context.Background(), Options{Cwd: r.dir, Base: "origin/main", MaxFunctionLines: 99, DupWindow: 6, Deps: r.deps()})
	if err != nil {
		t.Fatalf("run moved dup: %v", err)
	}
	for _, f := range rep.Findings {
		if f.Rule == RuleDuplication {
			t.Fatalf("unexpected duplication finding for pre-existing moved pair: %+v", f)
		}
	}

	// Newly created duplicate (only 1 copy existed in base) -> still reported.
	r2 := newRepo(t, map[string]string{
		"old.js": "function keep() { return 1; }\n",
		"new.js": "function run() {\n" + block + "\n" + block + "}\n",
	})
	r2.baseFiles = map[string]string{
		"old.js": "function run() {\n" + block + "}\n",
	}
	r2.dmFiles = []string{"old.js"}
	r2.status = "?? new.js\x00"
	rep2, err := Run(context.Background(), Options{Cwd: r2.dir, Base: "origin/main", MaxFunctionLines: 99, DupWindow: 6, Deps: r2.deps()})
	if err != nil {
		t.Fatalf("run new dup: %v", err)
	}
	var gotDup bool
	for _, f := range rep2.Findings {
		if f.Rule == RuleDuplication {
			gotDup = true
		}
	}
	if !gotDup {
		t.Fatalf("findings = %+v, want duplication finding for newly created duplicate", rep2.Findings)
	}
}

// A change that adds a third copy of a block that was already duplicated in the base still copies a block
// inside the change, and the probe must report it. Counting how many copies the base held only tells a
// pre-existing pair apart from a new copy when it is compared with the copies the change leaves.
func TestDuplicationReportsACopyAddedToAPreexistingPair(t *testing.T) {
	block := "const value = compute(input);\nstore(value);\nupdate(value);\nflush(value);\nlog(value);\nprint(value);\n"
	baseBody := "function run() {\n" + block + block + "}\n"
	body := "function run() {\n" + block + block + block + "}\n"
	r := newRepo(t, map[string]string{"web/app.js": body})
	r.baseFiles = map[string]string{"web/app.js": baseBody}
	// The third copy occupies new-side lines 14..19; the other two copies are untouched base lines.
	r.hunks["web/app.js"] = "diff --git a/web/app.js b/web/app.js\n--- a/web/app.js\n+++ b/web/app.js\n@@ -0,0 +14,6 @@\n+const value = compute(input);\n"
	rep, err := Run(context.Background(), Options{Cwd: r.dir, Base: "main", MaxComplexity: 99, MaxFunctionLines: 99, MaxFileLines: 99, DupWindow: 6, Deps: r.deps()})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	var found bool
	for _, f := range rep.Findings {
		if f.Rule == RuleDuplication && f.File == "web/app.js" && f.Line >= 14 && f.Line <= 19 {
			found = true
		}
	}
	if !found {
		t.Fatalf("findings = %+v, want a duplication finding for the copy added at web/app.js:14", rep.Findings)
	}
}

// A new function copied verbatim from one still present in the base is not code moved unchanged: the
// original remains, so the change added a function over the length bar. A base-body hash that only asks
// "did this text exist before" hides the copy instead of measuring what the change added.
func TestFunctionLengthReportsANewFunctionCopiedFromAnUnchangedOne(t *testing.T) {
	longFunc := "func original() {\n\t_ = 1\n\t_ = 1\n\t_ = 1\n\t_ = 1\n\t_ = 1\n\t_ = 1\n}\n"
	baseA := "package p\n\n" + longFunc
	currentA := baseA + "\nvar _ = 1\n"
	currentB := "package q\n\n" + longFunc
	r := newRepo(t, map[string]string{
		"pkg1/a.go": currentA,
		"pkg2/b.go": currentB,
	})
	r.baseFiles = map[string]string{"pkg1/a.go": baseA}
	// a.go only changes after its function (line 12); b.go is the new file and touches the copied function.
	r.hunks["pkg1/a.go"] = "diff --git a/pkg1/a.go b/pkg1/a.go\n--- a/pkg1/a.go\n+++ b/pkg1/a.go\n@@ -0,0 +12,1 @@\n+var _ = 1\n"
	r.hunks["pkg2/b.go"] = "diff --git a/pkg2/b.go b/pkg2/b.go\n--- a/pkg2/b.go\n+++ b/pkg2/b.go\n@@ -0,0 +1,10 @@\n+package q\n"
	rep, err := Run(context.Background(), Options{Cwd: r.dir, Base: "main", MaxComplexity: 99, MaxFunctionLines: 5, MaxFileLines: 99, DupWindow: 99, Deps: r.deps()})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	var found bool
	for _, f := range rep.Findings {
		if f.Rule == RuleFunctionLength && f.File == "pkg2/b.go" && f.Line == 3 {
			found = true
		}
	}
	if !found {
		t.Fatalf("findings = %+v, want a function-length finding for the copied function at pkg2/b.go:3", rep.Findings)
	}
}

// *_test.go files are not measured: the bar governs shipped code. A duplicated block in a Go test file is
// not a quality-probe finding, whether the probe measures other files or nothing at all.
func TestGoTestFilesAreNotMeasured(t *testing.T) {
	block := "const value = compute(input);\nstore(value);\nupdate(value);\nflush(value);\nlog(value);\nprint(value);\n"
	r := newRepo(t, map[string]string{"p/p_test.go": "package p\n\nfunc TestDuplicated(t *testing.T) {\n\t" + strings.ReplaceAll(block, "\n", "\t\n") + "\t" + strings.ReplaceAll(block, "\n", "\t\n") + "}\n"})
	r.status = "?? p/p_test.go\x00"
	rep, err := Run(context.Background(), Options{Cwd: r.dir, MaxComplexity: 99, MaxFunctionLines: 99, MaxFileLines: 99, DupWindow: 6, Deps: r.deps()})
	if err != nil && !errors.Is(err, ErrUnusable) {
		t.Fatalf("run: %v", err)
	}
	for _, f := range rep.Findings {
		if f.File == "p/p_test.go" {
			t.Fatalf("findings = %+v, want *_test.go files not measured", rep.Findings)
		}
	}
}

// Go's contract excludes only *_test.go: a production Go file under tests/ or named foo.test.go is
// still source the probe must measure, just as the surface probe measures tests/helper.go.
func TestGoSourceOutsideGoTestNamingIsMeasured(t *testing.T) {
	for _, rel := range []string{"tests/helper.go", "pkg/helper.test.go"} {
		t.Run(rel, func(t *testing.T) {
			r := newRepo(t, map[string]string{rel: "package helper\n\n" + sprawlingGoFunc + "\n"})
			r.status = "?? " + rel + "\x00"
			rep, err := Run(context.Background(), Options{Cwd: r.dir, MaxComplexity: 5, MaxFunctionLines: 5, DupWindow: 99, Deps: r.deps()})
			if err != nil {
				t.Fatalf("run: %v, want Go file %s measured", err, rel)
			}
			for _, f := range rep.Findings {
				if f.Rule == RuleComplexity && f.File == rel {
					return
				}
			}
			t.Fatalf("findings = %+v, want a complexity finding for %s", rep.Findings, rel)
		})
	}
}

// A new copy is reported even when it is inserted before the copy that already existed: the touched
// occurrence can be the earlier one, and the pair is still the same copied block.
func TestDuplicationReportsACopyInsertedBeforeAnExistingCopy(t *testing.T) {
	block := "const value = compute(input);\nstore(value);\nupdate(value);\nflush(value);\nlog(value);\nprint(value);\n"
	baseBody := "function run() {\n}\n" + block
	body := block + "function run() {\n}\n" + block
	r := newRepo(t, map[string]string{"web/app.js": body})
	r.baseFiles = map[string]string{"web/app.js": baseBody}
	r.hunks["web/app.js"] = "diff --git a/web/app.js b/web/app.js\n--- a/web/app.js\n+++ b/web/app.js\n@@ -0,0 +1,6 @@\n+const value = compute(input);\n"
	rep, err := Run(context.Background(), Options{Cwd: r.dir, Base: "main", MaxComplexity: 99, MaxFunctionLines: 99, MaxFileLines: 99, DupWindow: 6, Deps: r.deps()})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	for _, f := range rep.Findings {
		if f.Rule == RuleDuplication && f.File == "web/app.js" && f.Line >= 1 && f.Line <= 6 {
			return
		}
	}
	t.Fatalf("findings = %+v, want a duplication finding for the copy inserted at web/app.js:1", rep.Findings)
}
