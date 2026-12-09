package surface

import (
	"context"
	"errors"
	"path/filepath"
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

func TestRunReturnsErrUnusableWhenNoGoSourceChanged(t *testing.T) {
	diff := "diff --git a/app.py b/app.py\n+++ b/app.py\n@@ -1,0 +1,3 @@\n"
	report, err := Run(context.Background(), Options{
		Cwd:  "/repo",
		Deps: fakeDeps(map[string]string{"app.py": "print(1)\n"}, diff),
	})
	if !errors.Is(err, ErrUnusable) {
		t.Fatalf("Run() err = %v, want ErrUnusable", err)
	}
	if len(report.Skipped) != 1 || report.Skipped[0] != "py" {
		t.Errorf("Skipped = %v, want [py]", report.Skipped)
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
