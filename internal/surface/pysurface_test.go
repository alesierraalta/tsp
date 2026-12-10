package surface

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// TestRunMeasuresPythonSinksAcrossCategories is the Python counterpart of the Go category sweep.
func TestRunMeasuresPythonSinksAcrossCategories(t *testing.T) {
	src := `import os
import re
import pickle
import datetime
import requests
from flask import request

def handle(request, payload):
    open(request.args.get('path'))
    os.system(request.args.get('cmd'))
    cursor.execute("SELECT * FROM users WHERE name = '" + request.args.get('q') + "'")
    requests.get(request.args.get('url'))
    render_template_string('<h1>' + request.args.get('title') + '</h1>')
    pickle.loads(payload)
    re.compile(request.args.get('pattern'))
    request.args.get('name').lower()
    datetime.strptime(request.args.get('when'), '%Y')
    bytearray(int(request.args.get('n')))
    total = 0
    for i in range(request.args.get('n')):
        total += i
`
	report := runOn(t, map[string]string{"app.py": src}, diffFor("app.py", 22))
	if report.Unguarded() == 0 {
		t.Fatalf("expected unguarded Python rows, got %+v", report.Rows)
	}
	if got := measured(report); !strings.Contains(got, "python") {
		t.Fatalf("Measured = %q, want python named", got)
	}
	got := kindsOf(report)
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
		if got[want] == 0 {
			t.Errorf("missing expected Python sink kind %q; got %v", want, got)
		}
	}
	for _, row := range report.Rows {
		if !strings.HasPrefix(row.Function, "handle") {
			t.Errorf("row %+v attributed to the wrong function", row)
		}
		if row.Fidelity != FidelityHeuristic {
			t.Errorf("row fidelity = %q, want %q", row.Fidelity, FidelityHeuristic)
		}
		if row.Verdict != "" {
			t.Errorf("row verdict = %q, want empty", row.Verdict)
		}
	}
}

// TestRunIgnoresPythonCommentsAndStrings is the "what it cannot see" contract for Python.
func TestRunIgnoresPythonCommentsAndStrings(t *testing.T) {
	src := `import os

# open(request.args.get('path'))
def noop(request):
    """open(path) and os.system(cmd) run nothing here"""
    text = "os.system(cmd)"
    another = 'open(path)'
    return text + another
`
	report := runOn(t, map[string]string{"clean.py": src}, diffFor("clean.py", 9))
	if len(report.Rows) != 0 {
		t.Fatalf("expected no rows from comments, docstrings and strings, got %+v", report.Rows)
	}
}

// TestRunRecognizesPythonGuards covers the guarded acceptance case in Python.
func TestRunRecognizesPythonGuards(t *testing.T) {
	src := `import os

def read_beneath(request):
    target = request.args['file']
    if not target.startswith('/srv/data/'):
        raise PermissionError('denied')
    return open(target)

def read_sanitized(request):
    clean = os.path.basename(request.args['file'])
    return open(clean)

def read_validated(request):
    safe = validate_path(request.args['file'])
    return open(safe)
`
	report := runOn(t, map[string]string{"guarded.py": src}, diffFor("guarded.py", 16))
	if report.Unguarded() != 0 {
		t.Fatalf("expected 0 unguarded rows, got %d: %+v", report.Unguarded(), report.Rows)
	}
	if len(report.Rows) != 3 {
		t.Fatalf("expected 3 guarded rows in the inventory, got %+v", report.Rows)
	}
	for _, row := range report.Rows {
		if !row.Guarded || row.Guard == "" {
			t.Errorf("row %+v should be guarded with a guard reason", row)
		}
	}
}

// TestRunDoesNotLeakPythonGuards mirrors the Go leak suite for indentation-scoped guards.
func TestRunDoesNotLeakPythonGuards(t *testing.T) {
	src := `import os

def non_exiting_if(request, log):
    p = request.args['p']
    if p:
        log(p)
    open(p)

def else_branch(request):
    p = request.args['p']
    if len(p) < 10:
        log(p)
    else:
        open(p)

def reassigned(request):
    p = request.args['a']
    if p.startswith('/srv/'):
        return None
    p = request.args['b']
    open(p)

def sanitized_sibling(request):
    p = request.args['p']
    sanitize_path(p)
    open(p)
`
	report := runOn(t, map[string]string{"leaks.py": src}, diffFor("leaks.py", 27))
	unguarded := unguardedByFunction(report)
	for _, fn := range []string{"non_exiting_if", "else_branch", "reassigned", "sanitized_sibling"} {
		if unguarded[fn] == 0 {
			t.Errorf("function %s should have an unguarded row; rows=%+v", fn, report.Rows)
		}
	}
}

// TestRunPropagatesPythonTaintThroughAliasesAndFStrings covers aliasing and f-string expressions.
func TestRunPropagatesPythonTaintThroughAliasesAndFStrings(t *testing.T) {
	src := `import os

def aliased(request):
    first = request.args['path']
    second = first
    third = os.path.join('/srv', second)
    return open(third)

def formatted(request):
    name = request.form['name']
    return cursor.execute(f"SELECT * FROM t WHERE name = '{name}'")
`
	report := runOn(t, map[string]string{"alias.py": src}, diffFor("alias.py", 10))
	if len(report.Rows) != 2 {
		t.Fatalf("expected 2 rows (alias and f-string), got %+v", report.Rows)
	}
	if row := rowsOf(report, SinkFilesystemPath); len(row) != 1 || row[0].Input != "request.args" {
		t.Errorf("filesystem rows = %+v, want the root input request.args", row)
	}
	if row := rowsOf(report, SinkSQL); len(row) != 1 || row[0].Input != "request.form" {
		t.Errorf("sql rows = %+v, want the f-string input request.form", row)
	}
}

// TestRunNamesPythonMethodsByClass keeps the Go extractor's receiver naming.
func TestRunNamesPythonMethodsByClass(t *testing.T) {
	src := `class Loader:
    def read(self, request):
        return open(request.args['path'])

    def static_read(request):
        return open(request.args['other'])
`
	report := runOn(t, map[string]string{"loader.py": src}, diffFor("loader.py", 6))
	if len(report.Rows) != 2 {
		t.Fatalf("expected 2 rows, got %+v", report.Rows)
	}
	names := map[string]bool{}
	for _, row := range report.Rows {
		names[row.Function] = true
	}
	for _, want := range []string{"Loader.read", "Loader.static_read"} {
		if !names[want] {
			t.Errorf("missing function %q; got %v", want, names)
		}
	}
}

// TestRunReportsPythonOrigins checks the origin vocabulary carries over to Python.
func TestRunReportsPythonOrigins(t *testing.T) {
	src := `import os
import sys

def from_param(path):
    return open(path)

def from_env():
    return open(os.environ['FILE'])

def from_cli():
    return os.system(sys.argv[1])
`
	report := runOn(t, map[string]string{"origins.py": src}, diffFor("origins.py", 11))
	origins := map[string]Row{}
	for _, row := range report.Rows {
		origins[row.Function] = row
	}
	if row := origins["from_param"]; row.Origin != "param" || row.Input != "path" {
		t.Errorf("param row = %+v, want origin param input path", row)
	}
	if row := origins["from_env"]; row.Origin != "env" || row.Input != "os.environ" {
		t.Errorf("env row = %+v, want origin env input os.environ", row)
	}
	if row := origins["from_cli"]; row.Origin != "cli" || row.Input != "sys.argv" {
		t.Errorf("cli row = %+v, want origin cli input sys.argv", row)
	}
}

// TestRunTreatsUnlexablePythonAsUnmeasured keeps a broken file from being reported as clean.
func TestRunTreatsUnlexablePythonAsUnmeasured(t *testing.T) {
	_, err := Run(context.Background(), Options{
		Cwd:  "/repo",
		Deps: fakeDeps(map[string]string{"broken.py": "def broken():\n    text = \"unterminated\n"}, diffFor("broken.py", 2)),
	})
	if !errors.Is(err, ErrUnusable) {
		t.Fatalf("Run() err = %v, want ErrUnusable", err)
	}
}

// TestRunReadsPythonReturnAnnotations keeps a def whose header carries a return annotation measurable:
// a def with one was never recognised, so the file reported measured with no rows at all.
func TestRunReadsPythonReturnAnnotations(t *testing.T) {
	src := `import os

def handler(request) -> str:
    os.system(request.args.get('cmd'))
    return 'ok'

class Loader:
    def read(self, request) -> bytes:
        name = request.args.get('name')
        return open(os.path.join('/data', name))

def typed(request) -> dict[str, str]:
    return os.system(request.args.get('c'))
`
	report := runOn(t, map[string]string{"handler.py": src}, diffFor("handler.py", 13))
	if len(report.Rows) != 3 {
		t.Fatalf("expected 3 rows from the annotated defs, got %+v", report.Rows)
	}
	by := map[string]Row{}
	for _, row := range report.Rows {
		by[row.Function] = row
	}
	if row, ok := by["handler"]; !ok || row.SinkKind != SinkExec || row.Input != "request.args" || row.Line != 4 {
		t.Errorf("handler row = %+v (present %t), want exec on request.args at line 4", row, ok)
	}
	if row, ok := by["Loader.read"]; !ok || row.SinkKind != SinkFilesystemPath || row.Input != "request.args" || row.Line != 10 {
		t.Errorf("Loader.read row = %+v (present %t), want filesystem-path on request.args at line 10", row, ok)
	}
	if row, ok := by["typed"]; !ok || row.SinkKind != SinkExec || row.Line != 13 {
		t.Errorf("typed row = %+v (present %t), want exec on line 13 under a bracketed annotation", row, ok)
	}
}

// TestRunReadsPythonCallsWhoseClosingParenStandsAlone pins the logical line a bracketed call keeps: a
// closing paren on its own line must not end the statement the sink sits in.
func TestRunReadsPythonCallsWhoseClosingParenStandsAlone(t *testing.T) {
	src := `import os

def read(request):
    return open(
        os.path.join('/data', request.args.get('name'))
    )
`
	report := runOn(t, map[string]string{"calls.py": src}, diffFor("calls.py", 6))
	row := rowOn(report, "read", "request.args")
	if row == nil {
		t.Fatalf("missing read row on request.args; rows=%+v", report.Rows)
	}
	if row.SinkKind != SinkFilesystemPath {
		t.Errorf("read row = %+v, want filesystem-path", row)
	}
}

// TestRunMeasuresOneLinePythonDefs reads the body written on the header's own line, and keeps the def
// that follows it measurable.
func TestRunMeasuresOneLinePythonDefs(t *testing.T) {
	src := `import os

def short(request): return os.system(request.args.get('c'))

def following(request):
    return open(request.args.get('p'))
`
	report := runOn(t, map[string]string{"one.py": src}, diffFor("one.py", 6))
	if len(report.Rows) != 2 {
		t.Fatalf("expected 2 rows (the one-line body and the def after it), got %+v", report.Rows)
	}
	by := map[string]Row{}
	for _, row := range report.Rows {
		by[row.Function] = row
	}
	if row, ok := by["short"]; !ok || row.SinkKind != SinkExec || row.Line != 3 {
		t.Errorf("short row = %+v (present %t), want exec on line 3", row, ok)
	}
	if row, ok := by["following"]; !ok || row.SinkKind != SinkFilesystemPath || row.Line != 6 {
		t.Errorf("following row = %+v (present %t), want filesystem-path on line 6", row, ok)
	}
}
