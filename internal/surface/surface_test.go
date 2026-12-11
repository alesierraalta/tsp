package surface

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func fakeDeps(files map[string]string, diff string) Deps {
	return Deps{
		Git: func(dir string, args ...string) (string, error) {
			if len(args) >= 2 && args[0] == "rev-parse" && args[1] == "--show-toplevel" {
				return "/repo", nil
			}
			if len(args) > 0 && args[0] == "diff" {
				return diff, nil
			}
			if len(args) > 0 && args[0] == "ls-files" {
				return "", nil
			}
			return "", nil
		},
		ReadFile: func(path string) ([]byte, error) {
			rel := filepath.ToSlash(strings.TrimPrefix(path, "/repo/"))
			body, ok := files[rel]
			if !ok {
				return nil, errors.New("not found: " + rel)
			}
			return []byte(body), nil
		},
	}
}

func TestRunReportsUnguardedSinksAcrossCategories(t *testing.T) {
	src := `package app

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

func Handle(w http.ResponseWriter, r *http.Request, db *sql.DB, n int, tz string) {
	path := r.FormValue("path")
	_, _ = os.ReadFile(path)
	cmd := os.Getenv("CMD")
	_ = exec.Command(cmd)
	q := r.FormValue("q")
	_, _ = db.Query("SELECT * FROM users WHERE name = '" + q + "'")
	_, _ = http.Get(r.FormValue("url"))
	var dst map[string]any
	_ = json.Unmarshal([]byte(q), &dst)
	fmt.Fprintf(w, "hi %s", q)
	_, _ = regexp.Compile(q)
	_ = strings.ToLower(q)
	_, _ = time.LoadLocation(tz)
	_ = make([]byte, n)
	var sum int
	for i := 0; i < n; i++ {
		sum += i
	}
	_ = sum
}
`
	diff := "diff --git a/app.go b/app.go\n+++ b/app.go\n@@ -1,0 +1,33 @@\n"
	report, err := Run(context.Background(), Options{
		Cwd:  "/repo",
		Deps: fakeDeps(map[string]string{"app.go": src}, diff),
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if report.Unguarded() == 0 {
		t.Fatalf("expected unguarded rows, got %+v", report.Rows)
	}
	gotKinds := map[string]bool{}
	for _, row := range report.Rows {
		if row.Verdict != "" {
			t.Errorf("row verdict = %q, want empty", row.Verdict)
		}
		if row.Guarded {
			t.Errorf("row %+v unexpectedly marked guarded", row)
		}
		gotKinds[row.SinkKind] = true
	}
	for _, want := range []string{
		SinkFilesystemPath,
		SinkExec,
		SinkSQL,
		SinkNetworkURL,
		SinkTemplateHTML,
		SinkDeserialization,
		SinkRegex,
		SinkCaseLocale,
		SinkTimezone,
		SinkBoundedLoopAlloc,
		SinkArithmetic,
	} {
		if !gotKinds[want] {
			t.Errorf("missing expected sink kind %q; got %v", want, gotKinds)
		}
	}
	if len(report.NotChecked) == 0 {
		t.Errorf("expected explicit NotChecked notes")
	}
}

func TestRunRecognizesGuardedPathsAndParameterizedSQL(t *testing.T) {
	src := `package app

import (
	"database/sql"
	"html"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func SafeHandler(w http.ResponseWriter, r *http.Request, db *sql.DB, n int) error {
	name := r.FormValue("name")
	clean := filepath.Clean(name)
	if !strings.HasPrefix(clean, "/srv/data/") {
		return os.ErrPermission
	}
	_, _ = os.ReadFile(clean)

	// Parameterized query: literal SQL with bind param is not an SQL sink.
	_, _ = db.Query("SELECT * FROM users WHERE name = $1", name)

	// Escaped HTML output is guarded.
	safe := html.EscapeString(name)
	_, _ = w.Write([]byte(safe))

	// Bounded allocation is guarded.
	if n < 0 || n > 1024 {
		return os.ErrInvalid
	}
	_ = make([]byte, n)
	return nil
}
`
	diff := "diff --git a/safe.go b/safe.go\n+++ b/safe.go\n@@ -1,0 +1,33 @@\n"
	report, err := Run(context.Background(), Options{
		Cwd:  "/repo",
		Deps: fakeDeps(map[string]string{"safe.go": src}, diff),
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if report.Unguarded() != 0 {
		t.Fatalf("expected 0 unguarded rows, got %d: %+v", report.Unguarded(), report.Rows)
	}
	if len(report.Rows) < 3 {
		t.Fatalf("expected guarded rows to still be listed in inventory, got %+v", report.Rows)
	}
	for _, row := range report.Rows {
		if row.SinkKind == SinkSQL {
			t.Errorf("parameterized SQL should not be reported as SQL sink: %+v", row)
		}
		if !row.Guarded || row.Guard == "" {
			t.Errorf("row %+v should be guarded with a guard reason", row)
		}
	}
}

func TestRunReturnsErrUnusableWhenNoMeasurableSourceChanged(t *testing.T) {
	diff := "diff --git a/app.rb b/app.rb\n+++ b/app.rb\n@@ -1,0 +1,3 @@\n"
	report, err := Run(context.Background(), Options{
		Cwd:  "/repo",
		Deps: fakeDeps(map[string]string{"app.rb": "puts 1\n"}, diff),
	})
	if !errors.Is(err, ErrUnusable) {
		t.Fatalf("Run() err = %v, want ErrUnusable", err)
	}
	if len(report.Skipped) != 1 || report.Skipped[0] != "rb" {
		t.Errorf("Skipped = %v, want [rb]", report.Skipped)
	}
}

func TestRunMeasuresEveryLanguageTheChangeTouches(t *testing.T) {
	src := `package app

import "os"

func Read(path string) {
	_, _ = os.ReadFile(path)
}
`
	js := `const fs = require('fs');

function read(req) {
  return fs.readFileSync(req.query.path);
}
`
	diff := "diff --git a/app.go b/app.go\n+++ b/app.go\n@@ -1,0 +1,7 @@\n" +
		"diff --git a/app.js b/app.js\n+++ b/app.js\n@@ -1,0 +1,5 @@\n"
	report, err := Run(context.Background(), Options{
		Cwd:  "/repo",
		Deps: fakeDeps(map[string]string{"app.go": src, "app.js": js}, diff),
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if got := strings.Join(report.Measured, ","); got != "go,javascript" {
		t.Fatalf("Measured = %q, want go,javascript", got)
	}
	files := map[string]string{}
	for _, row := range report.Rows {
		files[row.File] = row.Fidelity
	}
	if files["app.go"] != "" {
		t.Errorf("Go row fidelity = %q, want empty (go/ast is not a heuristic)", files["app.go"])
	}
	if files["app.js"] != FidelityHeuristic {
		t.Errorf("JS row fidelity = %q, want %q", files["app.js"], FidelityHeuristic)
	}
}

func TestRunNamesEachMeasuredLanguageOnce(t *testing.T) {
	first := "import os\n\ndef read(path):\n    return open(path)\n"
	second := "import os\n\ndef write(path):\n    return os.remove(path)\n"
	diff := "diff --git a/first.py b/first.py\n+++ b/first.py\n@@ -1,0 +1,4 @@\n" +
		"diff --git a/second.py b/second.py\n+++ b/second.py\n@@ -1,0 +1,4 @@\n"
	report, err := Run(context.Background(), Options{
		Cwd:  "/repo",
		Deps: fakeDeps(map[string]string{"first.py": first, "second.py": second}, diff),
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if got := strings.Join(report.Measured, ","); got != "python" {
		t.Fatalf("Measured = %q, want each language named once", got)
	}
	if len(report.Rows) == 0 {
		t.Fatalf("expected rows from both Python files, got %+v", report.Rows)
	}
}

func TestRunNeverSkipsAFileItMeasured(t *testing.T) {
	js := "function read(req) {\n  return fs.readFileSync(req.query.path);\n}\n"
	py := "def read(path):\n    return open(path)\n"
	ruby := "puts 1\n"
	diff := "diff --git a/app.js b/app.js\n+++ b/app.js\n@@ -1,0 +1,3 @@\n" +
		"diff --git a/app.py b/app.py\n+++ b/app.py\n@@ -1,0 +1,2 @@\n" +
		"diff --git a/app.rb b/app.rb\n+++ b/app.rb\n@@ -1,0 +1,1 @@\n"
	report, err := Run(context.Background(), Options{
		Cwd:  "/repo",
		Deps: fakeDeps(map[string]string{"app.js": js, "app.py": py, "app.rb": ruby}, diff),
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if got := strings.Join(report.Measured, ","); got != "javascript,python" {
		t.Fatalf("Measured = %q, want javascript,python", got)
	}
	if len(report.Skipped) != 1 || report.Skipped[0] != "rb" {
		t.Fatalf("Skipped = %v, want only the extension no extractor reads", report.Skipped)
	}
}

func TestRunScopesToTouchedFunctionsOnly(t *testing.T) {
	src := `package app

import "os"

func Untouched(path string) {
	_, _ = os.ReadFile(path)
}

func Touched(path string) {
	_ = len(path)
}
`
	// Only lines 9-11 (Touched) changed.
	diff := "diff --git a/app.go b/app.go\n+++ b/app.go\n@@ -9,3 +9,3 @@\n"
	report, err := Run(context.Background(), Options{
		Cwd:  "/repo",
		Deps: fakeDeps(map[string]string{"app.go": src}, diff),
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if len(report.Rows) != 0 {
		t.Fatalf("expected 0 rows for untouched sink, got %+v", report.Rows)
	}
}

func TestRunDoesNotLeakGuardsAcrossScopesOrInputs(t *testing.T) {
	src := `package app

import (
	"html"
	"log"
	"net/http"
	"os"
	"os/exec"
)

func NonExitingIfLeaks(p string) {
	if len(p) > 0 {
		log.Println(p)
	}
	_, _ = os.ReadFile(p)
}

func ElseBranchUnguarded(p string) {
	if len(p) < 10 {
		log.Println(p)
	} else {
		_, _ = os.ReadFile(p)
	}
}

func SwitchWithoutExitingDefault(cmd string) {
	switch cmd {
	case "ls":
		log.Println(cmd)
	}
	_ = exec.Command(cmd)
}

func SanitizedSiblingDoesNotGuardOriginal(name string) {
	_ = html.EscapeString(name)
	_, _ = os.ReadFile(name)
}

func MultiArgReportsUnguardedSecondInput(safeCmd, rawArg string) {
	if safeCmd != "ls" {
		return
	}
	_ = exec.Command(safeCmd, rawArg)
}

func ReassignmentClearsPriorGuard(r *http.Request) {
	p := r.FormValue("a")
	if p != "ok" {
		return
	}
	p = r.FormValue("b")
	_, _ = os.ReadFile(p)
}
`
	diff := "diff --git a/leaks.go b/leaks.go\n+++ b/leaks.go\n@@ -1,0 +1,54 @@\n"
	report, err := Run(context.Background(), Options{
		Cwd:  "/repo",
		Deps: fakeDeps(map[string]string{"leaks.go": src}, diff),
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	unguardedByFunc := map[string]int{}
	for _, row := range report.Rows {
		if !row.Guarded {
			unguardedByFunc[row.Function]++
		}
	}
	for _, fn := range []string{
		"NonExitingIfLeaks",
		"ElseBranchUnguarded",
		"SwitchWithoutExitingDefault",
		"SanitizedSiblingDoesNotGuardOriginal",
		"MultiArgReportsUnguardedSecondInput",
		"ReassignmentClearsPriorGuard",
	} {
		if unguardedByFunc[fn] == 0 {
			t.Errorf("function %s should have an unguarded row; rows=%+v", fn, report.Rows)
		}
	}
}

func TestRunDetectsInlineDirectSourcesAndValidationErrChecks(t *testing.T) {
	src := `package app

import (
	"os"
	"os/exec"
)

func InlineDirect() {
	_, _ = os.ReadFile(os.Getenv("FILE"))
	_ = exec.Command(os.Args[1])
}

func ValidatedWithErrCheck(p string) error {
	if err := validatePath(p); err != nil {
		return err
	}
	_, _ = os.ReadFile(p)
	return nil
}

func UnrelatedErrCheckDoesNotGuard(p string) error {
	if err := logPath(p); err != nil {
		return err
	}
	_, _ = os.ReadFile(p)
	return nil
}

func UncheckedValidatorDoesNotGuard(p string) {
	_ = validatePath(p)
	_, _ = os.ReadFile(p)
}

func validatePath(string) error { return nil }
func logPath(string) error      { return nil }
`
	diff := "diff --git a/inline.go b/inline.go\n+++ b/inline.go\n@@ -1,0 +1,36 @@\n"
	report, err := Run(context.Background(), Options{
		Cwd:  "/repo",
		Deps: fakeDeps(map[string]string{"inline.go": src}, diff),
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	byFunc := map[string][]Row{}
	for _, r := range report.Rows {
		byFunc[r.Function] = append(byFunc[r.Function], r)
	}
	if len(byFunc["InlineDirect"]) != 2 {
		t.Errorf("InlineDirect rows = %+v, want 2", byFunc["InlineDirect"])
	}
	if len(byFunc["ValidatedWithErrCheck"]) != 1 || !byFunc["ValidatedWithErrCheck"][0].Guarded {
		t.Errorf("ValidatedWithErrCheck rows = %+v, want 1 guarded", byFunc["ValidatedWithErrCheck"])
	}
	if len(byFunc["UnrelatedErrCheckDoesNotGuard"]) != 1 || byFunc["UnrelatedErrCheckDoesNotGuard"][0].Guarded {
		t.Errorf("UnrelatedErrCheckDoesNotGuard rows = %+v, want 1 unguarded", byFunc["UnrelatedErrCheckDoesNotGuard"])
	}
	if len(byFunc["UncheckedValidatorDoesNotGuard"]) != 1 || byFunc["UncheckedValidatorDoesNotGuard"][0].Guarded {
		t.Errorf("UncheckedValidatorDoesNotGuard rows = %+v, want 1 unguarded", byFunc["UncheckedValidatorDoesNotGuard"])
	}
}

func TestRunVisitsLabeledSelectTypeSwitchAndFuncLit(t *testing.T) {
	src := `package app

import "os"

func ComplexStmts(p string, ch <-chan string, v any) {
loop:
	for i := 0; i < 1; i++ {
		_, _ = os.ReadFile(p)
		break loop
	}
	select {
	case <-ch:
		_, _ = os.Stat(p)
	}
	switch v.(type) {
	case string:
		_, _ = os.Lstat(p)
	}
	fn := func(q string) {
		_, _ = os.Open(q)
	}
	fn(p)
}
`
	diff := "diff --git a/complex.go b/complex.go\n+++ b/complex.go\n@@ -1,0 +1,24 @@\n"
	report, err := Run(context.Background(), Options{
		Cwd:  "/repo",
		Deps: fakeDeps(map[string]string{"complex.go": src}, diff),
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if report.Unguarded() != 4 {
		t.Fatalf("expected 4 unguarded rows across labeled/select/typeswitch/funclit, got %d: %+v", report.Unguarded(), report.Rows)
	}
}

func TestRunReturnsErrUnusableOnUnparseableGoFile(t *testing.T) {
	diff := "diff --git a/broken.go b/broken.go\n+++ b/broken.go\n@@ -1,0 +1,2 @@\n"
	_, err := Run(context.Background(), Options{
		Cwd:  "/repo",
		Deps: fakeDeps(map[string]string{"broken.go": "package broken\nfunc (\n"}, diff),
	})
	if !errors.Is(err, ErrUnusable) {
		t.Fatalf("Run() err = %v, want ErrUnusable", err)
	}
}

// TestRunSkipsTestFilesOfEveryLanguage gives JavaScript, TypeScript and Python the same test-file
// exclusion Go has always had.
func TestRunSkipsTestFilesOfEveryLanguage(t *testing.T) {
	t.Run("a change that touches only test files measures nothing", func(t *testing.T) {
		files := map[string]string{
			"foo.test.js":        "fs.readFileSync(req.query.p);\n",
			"test_foo.py":        "open(request.args['p'])\n",
			"helper_test.py":     "open(request.args['p'])\n",
			"__tests__/x.ts":     "execSync(req.query.c);\n",
			"tests/deep/util.py": "open(request.args['p'])\n",
			"src/widget.spec.ts": "execSync(req.query.c);\n",
		}
		diff := diffFor("foo.test.js", 1) + diffFor("test_foo.py", 1) +
			diffFor("helper_test.py", 1) + diffFor("__tests__/x.ts", 1) +
			diffFor("tests/deep/util.py", 1) + diffFor("src/widget.spec.ts", 1)
		if _, err := Run(context.Background(), Options{Cwd: "/repo", Deps: fakeDeps(files, diff)}); !errors.Is(err, ErrUnusable) {
			t.Fatalf("Run() err = %v, want ErrUnusable", err)
		}
	})

	t.Run("a test file next to a source file is not measured", func(t *testing.T) {
		files := map[string]string{
			"app.js":         "function read(req) {\n  return fs.readFileSync(req.query.path);\n}\n",
			"foo.test.js":    "function probe(req) {\n  fs.readFileSync(req.query.p);\n}\n",
			"helper_test.py": "def probe(request):\n    open(request.args['p'])\n",
		}
		diff := diffFor("app.js", 3) + diffFor("foo.test.js", 3) + diffFor("helper_test.py", 2)
		report := runOn(t, files, diff)
		if got := measured(report); got != "javascript" {
			t.Fatalf("Measured = %q, want only javascript", got)
		}
		for _, row := range report.Rows {
			if row.File != "app.js" {
				t.Errorf("row %+v came from a test file", row)
			}
		}
	})
}

// TestRunNamesAChangedFileItCouldNotRead keeps a file the extractor fails on from disappearing from
// the report once another file is measured.
func TestRunNamesAChangedFileItCouldNotRead(t *testing.T) {
	goSource := "package app\n\nimport \"os\"\n\nfunc Read(path string) {\n\t_, _ = os.ReadFile(path)\n}\n"
	t.Run("javascript", func(t *testing.T) {
		files := map[string]string{
			"app.go":        goSource,
			"app/broken.js": "const s = 'unterminated\nfs.readFileSync(p);\n",
		}
		report := runOn(t, files, diffFor("app.go", 7)+diffFor("app/broken.js", 2))
		if len(report.Rows) != 1 || report.Rows[0].File != "app.go" {
			t.Fatalf("rows = %+v, want the one Go row", report.Rows)
		}
		want := "app/broken.js: could not be read (unterminated string); not measured"
		for _, note := range report.NotChecked {
			if note == want {
				return
			}
		}
		t.Fatalf("NotChecked = %v, want %q", report.NotChecked, want)
	})

	t.Run("go", func(t *testing.T) {
		files := map[string]string{
			"app.js":        "function read(req) {\n  return fs.readFileSync(req.query.path);\n}\n",
			"pkg/broken.go": "package pkg\nfunc (\n",
		}
		report := runOn(t, files, diffFor("app.js", 3)+diffFor("pkg/broken.go", 2))
		if len(report.Rows) != 1 || report.Rows[0].File != "app.js" {
			t.Fatalf("rows = %+v, want the one JavaScript row", report.Rows)
		}
		for _, note := range report.NotChecked {
			if strings.HasPrefix(note, "pkg/broken.go: could not be read (") && strings.HasSuffix(note, "); not measured") {
				return
			}
		}
		t.Fatalf("NotChecked = %v, want a note naming pkg/broken.go", report.NotChecked)
	})
}

// TestRunMeasuresGoOutsideTestDirectories keeps Go's own contract — only *_test.go is excluded — while
// JavaScript and TypeScript drop a test directory the way the gate does.
func TestRunMeasuresGoOutsideTestDirectories(t *testing.T) {
	goSource := "package helper\n\nimport \"os\"\n\nfunc Read(path string) {\n\t_, _ = os.ReadFile(path)\n}\n"
	jsSource := "function read(req) {\n  return fs.readFileSync(req.query.p);\n}\n"
	t.Run("tests/helper.go is measured", func(t *testing.T) {
		report := runOn(t, map[string]string{"tests/helper.go": goSource}, diffFor("tests/helper.go", 7))
		if got := measured(report); got != "go" {
			t.Fatalf("Measured = %q, want go", got)
		}
		if row := rowFor(report, "Read"); row == nil || row.File != "tests/helper.go" {
			t.Fatalf("rows = %+v, want the row of tests/helper.go", report.Rows)
		}
	})
	t.Run("tests/x.js is skipped", func(t *testing.T) {
		files := map[string]string{"tests/helper.go": goSource, "tests/x.js": jsSource}
		report := runOn(t, files, diffFor("tests/helper.go", 7)+diffFor("tests/x.js", 3))
		if got := measured(report); got != "go" {
			t.Fatalf("Measured = %q, want only go", got)
		}
		for _, row := range report.Rows {
			if row.File != "tests/helper.go" {
				t.Errorf("row %+v came from a test file", row)
			}
		}
		if _, err := Run(context.Background(), Options{
			Cwd:  "/repo",
			Deps: fakeDeps(map[string]string{"tests/x.js": jsSource}, diffFor("tests/x.js", 3)),
		}); !errors.Is(err, ErrUnusable) {
			t.Fatalf("a change that touches only tests/x.js: Run() err = %v, want ErrUnusable", err)
		}
	})
}

// TestRunDoesNotListExcludedFilesAsSkipped keeps a test file out of skipped: it is excluded from the
// probe, not an extension no extractor reads, which is what a _test.go change reported before.
func TestRunDoesNotListExcludedFilesAsSkipped(t *testing.T) {
	files := map[string]string{
		"app.js":      "function read(req) {\n  return fs.readFileSync(req.query.p);\n}\n",
		"foo.test.js": "execSync(req.query.c);\n",
		"app.go":      "package app\n\nfunc Hello() {}\n",
		"app_test.go": "package app\n\nfunc TestHello(t *testing.T) {}\n",
		"notes.rb":    "puts 1\n",
	}
	diff := diffFor("app.js", 3) + diffFor("foo.test.js", 1) + diffFor("app.go", 3) +
		diffFor("app_test.go", 3) + diffFor("notes.rb", 1)
	report := runOn(t, files, diff)
	if got := strings.Join(report.Skipped, ","); got != "rb" {
		t.Fatalf("Skipped = %v, want only the unsupported extension rb", report.Skipped)
	}
}

// TestTestSourceVocabularyMatchesTheGate pins the copy of the gate's non-production source rule. The
// surface package may not import gate (.tsp-arch.json forbids the edge: a probe has to run outside a
// session), so internal/gate/gate.go is read as source here: its excludedDirs (:30) is parsed out of
// the file and compared with testDirs in both directions, and the file-name rules of
// IsProductionSource (:133) are held by the behavioural cases below. Change one side and this test
// fails until the other follows.
func TestTestSourceVocabularyMatchesTheGate(t *testing.T) {
	gateDirs := readGateExcludedDirs(t, "../gate/gate.go")
	for dir := range testDirs {
		if !gateDirs[dir] {
			t.Errorf("testDirs names %q, which gate.go's excludedDirs does not", dir)
		}
	}
	for dir := range gateDirs {
		if !testDirs[dir] {
			t.Errorf("gate.go excludes %q but testDirs does not, so the copy is out of sync", dir)
		}
	}
	for dir := range gateDirs {
		for _, name := range []string{"app.js", "app.ts", "app.py"} {
			if !isTestSource(dir + "/" + name) {
				t.Errorf("%s/%s = measured, want the gate's exclusion", dir, name)
			}
		}
		if isTestSource(dir + "/app.go") {
			t.Errorf("%s/app.go = excluded, want Go's narrower rule (only *_test.go)", dir)
		}
	}
	for _, dir := range []string{"src", "lib", "app", "pkg", "internal", "web"} {
		if isTestSource(dir+"/app.js") || isTestSource(dir+"/app.py") {
			t.Errorf("%s/ is not in gate.go's excludedDirs but was excluded", dir)
		}
	}
	for _, want := range []struct {
		rel  string
		test bool
	}{
		{"app.js", false},
		{"app.ts", false},
		{"app.tsx", false},
		{"app.py", false},
		{"app.test.js", true},
		{"app.spec.ts", true},
		{"nested/dir/app.test.ts", true},
		{"types.d.ts", true},
		{"app-test.js", false},
		{"app_test.js", false},
		{"test_app.py", true},
		{"app_test.py", true},
		{"app_test.go", true},
		{"tests/app.go", false},
	} {
		if got := isTestSource(want.rel); got != want.test {
			t.Errorf("isTestSource(%q) = %t, want %t", want.rel, got, want.test)
		}
	}
}

// readGateExcludedDirs parses the excludedDirs composite literal out of the gate's source. The probe
// may not import gate, so it reads the vocabulary the only way an analyzer can: as a file.
func readGateExcludedDirs(t *testing.T, path string) map[string]bool {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
	if err != nil {
		t.Fatalf("cannot parse %s: %v", path, err)
	}
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.VAR {
			continue
		}
		for _, spec := range gen.Specs {
			value, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, name := range value.Names {
				if name.Name != "excludedDirs" || i >= len(value.Values) {
					continue
				}
				lit, ok := value.Values[i].(*ast.CompositeLit)
				if !ok {
					continue
				}
				dirs := map[string]bool{}
				for _, elt := range lit.Elts {
					kv, ok := elt.(*ast.KeyValueExpr)
					if !ok {
						continue
					}
					key, ok := kv.Key.(*ast.BasicLit)
					if !ok || key.Kind != token.STRING {
						continue
					}
					if unquoted, err := strconv.Unquote(key.Value); err == nil {
						dirs[unquoted] = true
					}
				}
				return dirs
			}
		}
	}
	t.Fatalf("%s declares no excludedDirs composite literal", path)
	return nil
}

// TestRunNamesEveryUnreadableFileWhenNothingIsMeasured keeps the exit-2 message honest: with no file
// readable, each changed path and its reason still reaches the caller.
func TestRunNamesEveryUnreadableFileWhenNothingIsMeasured(t *testing.T) {
	diff := diffFor("app/broken.js", 2) + diffFor("tools/gen.py", 1)
	_, err := Run(context.Background(), Options{
		Cwd:  "/repo",
		Deps: fakeDeps(map[string]string{}, diff),
	})
	if !errors.Is(err, ErrUnusable) {
		t.Fatalf("Run() err = %v, want ErrUnusable", err)
	}
	for _, want := range []string{"app/broken.js", "tools/gen.py", "could not be read"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %q", err, want)
		}
	}
}
