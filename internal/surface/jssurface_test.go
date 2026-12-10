package surface

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// diffFor is a unified diff that marks the first n lines of one file as changed.
func diffFor(name string, lines int) string {
	return fmt.Sprintf("diff --git a/%s b/%s\n+++ b/%s\n@@ -1,0 +1,%d @@\n", name, name, name, lines)
}

func runOn(t *testing.T, files map[string]string, diff string) Report {
	t.Helper()
	report, err := Run(context.Background(), Options{Cwd: "/repo", Deps: fakeDeps(files, diff)})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	return report
}

func kindsOf(report Report) map[string]int {
	kinds := map[string]int{}
	for _, row := range report.Rows {
		kinds[row.SinkKind]++
	}
	return kinds
}

func rowsOf(report Report, kind string) []Row {
	var rows []Row
	for _, row := range report.Rows {
		if row.SinkKind == kind {
			rows = append(rows, row)
		}
	}
	return rows
}

func measured(report Report) string {
	return strings.Join(report.Measured, ",")
}

func unguardedByFunction(report Report) map[string]int {
	counts := map[string]int{}
	for _, row := range report.Rows {
		if !row.Guarded {
			counts[row.Function]++
		}
	}
	return counts
}

// TestRunMeasuresJavaScriptSinksAcrossCategories is the JS counterpart of the Go category sweep:
// every sink kind the contract names, reached from a request value, with an empty verdict.
func TestRunMeasuresJavaScriptSinksAcrossCategories(t *testing.T) {
	src := `const fs = require('fs');
const { exec } = require('child_process');

function handle(req, res, payload) {
  fs.readFileSync(req.query.path);
  exec(req.query.cmd);
  db.query("SELECT * FROM users WHERE name = '" + req.query.q + "'");
  fetch(req.query.url);
  res.send('<h1>' + req.query.title + '</h1>');
  JSON.parse(payload);
  new RegExp(req.query.pattern);
  req.query.name.toLowerCase();
  req.query.when.toLocaleString();
  new Array(req.query.count);
  let total = 0;
  for (let i = 0; i < req.query.n; i++) {
    total += i;
  }
}
`
	report := runOn(t, map[string]string{"app.js": src}, diffFor("app.js", 21))
	if report.Unguarded() == 0 {
		t.Fatalf("expected unguarded JS rows, got %+v", report.Rows)
	}
	if got := measured(report); !strings.Contains(got, "javascript") {
		t.Fatalf("Measured = %q, want javascript named", got)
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
			t.Errorf("missing expected JS sink kind %q; got %v", want, got)
		}
	}
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(raw), `"fidelity":"heuristic"`) {
		t.Errorf("expected JS rows to state they are heuristic, got %s", raw)
	}
	for _, row := range report.Rows {
		if row.Verdict != "" {
			t.Errorf("row verdict = %q, want empty", row.Verdict)
		}
		if row.Guarded {
			t.Errorf("row %+v unexpectedly marked guarded", row)
		}
	}
}

// TestRunMeasuresTypeScriptThroughTheSameTokenizer covers the TS half of the same file family:
// type annotations, generics and arrow functions are still read.
func TestRunMeasuresTypeScript(t *testing.T) {
	src := `import * as fs from 'fs';

export async function load(req: Request, id: string): Promise<string> {
  const file: string = req.query.file as string;
  return fs.readFileSync(file, 'utf8');
}

export const handler = async (req: Request) => {
  const q: string = req.body.q;
  return db.query(` + "`SELECT * FROM t WHERE n = '${q}'`" + `);
};
`
	report := runOn(t, map[string]string{"app.ts": src}, diffFor("app.ts", 12))
	if got := measured(report); !strings.Contains(got, "typescript") {
		t.Fatalf("Measured = %q, want typescript named", got)
	}
	byKind := map[string]Row{}
	for _, row := range report.Rows {
		byKind[row.SinkKind] = row
	}
	if row, ok := byKind[SinkFilesystemPath]; !ok || row.Function != "load" || row.Input != "req.query.file" {
		t.Errorf("filesystem row = %+v (present %t), want load reading req.query.file", row, ok)
	}
	if row, ok := byKind[SinkSQL]; !ok || row.Function != "handler" || row.Input != "req.body.q" {
		t.Errorf("sql row = %+v (present %t), want handler querying req.body.q", row, ok)
	}
}

// TestRunIgnoresJavaScriptCommentsStringsAndRegexLiterals is the "what it cannot see" contract:
// text that only looks like a sink is not a sink.
func TestRunIgnoresJavaScriptCommentsStringsAndRegexLiterals(t *testing.T) {
	src := `// fs.readFileSync(req.query.path)
/* exec(req.query.cmd)
   db.query(req.query.sql) */
const examples = "fs.readFileSync(path)";
const matcher = /exec\(req\.query\.cmd\)/;

function noop(req) {
  const text = 'exec(' + req.query.x + ')';
  return text;
}
`
	report := runOn(t, map[string]string{"clean.js": src}, diffFor("clean.js", 11))
	if len(report.Rows) != 0 {
		t.Fatalf("expected no rows from comments, strings and regex literals, got %+v", report.Rows)
	}
}

// TestRunRecognizesJavaScriptGuards covers the guarded acceptance case: a containment check whose
// body exits, and a sanitizer whose result is what reaches the sink.
func TestRunRecognizesJavaScriptGuards(t *testing.T) {
	src := `const fs = require('fs');
const path = require('path');

function readBeneath(req) {
  const target = req.query.file;
  if (!target.startsWith('/srv/data/')) {
    throw new Error('denied');
  }
  return fs.readFileSync(target);
}

function readSanitized(req) {
  const clean = path.basename(req.query.file);
  return fs.readFileSync(clean);
}

function readValidated(req) {
  const safe = validatePath(req.query.file);
  return fs.readFileSync(safe);
}
`
	report := runOn(t, map[string]string{"guarded.js": src}, diffFor("guarded.js", 20))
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

// TestRunDoesNotLeakJavaScriptGuards mirrors the Go leak suite: a guard applies only where it holds.
func TestRunDoesNotLeakJavaScriptGuards(t *testing.T) {
	src := `const fs = require('fs');

function nonExitingIf(req, log) {
  const p = req.query.p;
  if (p) {
    log(p);
  }
  fs.readFileSync(p);
}

function elseBranch(req) {
  const p = req.query.p;
  if (p.length < 10) {
    log(p);
  } else {
    fs.readFileSync(p);
  }
}

function reassigned(req) {
  let p = req.query.a;
  if (p.startsWith('/srv/')) {
    return null;
  }
  p = req.query.b;
  fs.readFileSync(p);
}

function sanitizedSibling(req) {
  const p = req.query.p;
  sanitizePath(p);
  fs.readFileSync(p);
}
`
	report := runOn(t, map[string]string{"leaks.js": src}, diffFor("leaks.js", 30))
	unguarded := unguardedByFunction(report)
	for _, fn := range []string{"nonExitingIf", "elseBranch", "reassigned", "sanitizedSibling"} {
		if unguarded[fn] == 0 {
			t.Errorf("function %s should have an unguarded row; rows=%+v", fn, report.Rows)
		}
	}
}

// TestRunPropagatesJavaScriptTaintThroughAliasesAndTemplates names the propagation cases JS makes
// unavoidable: local aliases, concatenation, and template-literal interpolation.
func TestRunPropagatesJavaScriptTaintThroughAliasesAndTemplates(t *testing.T) {
	src := "const fs = require('fs');\n\n" +
		"function aliased(req) {\n" +
		"  const first = req.query.path;\n" +
		"  const second = first;\n" +
		"  const third = second + '.txt';\n" +
		"  return fs.readFileSync(third);\n" +
		"}\n\n" +
		"function templated(req) {\n" +
		"  return db.query(`SELECT * FROM t WHERE name = '${req.query.name}'`);\n" +
		"}\n"
	report := runOn(t, map[string]string{"alias.js": src}, diffFor("alias.js", 13))
	if len(report.Rows) != 2 {
		t.Fatalf("expected 2 rows (alias and template), got %+v", report.Rows)
	}
	if row := rowsOf(report, SinkFilesystemPath); len(row) != 1 || row[0].Input != "req.query.path" {
		t.Errorf("filesystem rows = %+v, want the root input req.query.path", row)
	}
	if row := rowsOf(report, SinkSQL); len(row) != 1 || row[0].Input != "req.query.name" {
		t.Errorf("sql rows = %+v, want the interpolated req.query.name", row)
	}
	for _, row := range report.Rows {
		if row.Function != "aliased" && row.Function != "templated" {
			t.Errorf("row %+v attributed to the wrong function", row)
		}
	}
}

// TestRunReportsJavaScriptOrigins checks the origin vocabulary the Go extractor uses carries over.
func TestRunReportsJavaScriptOrigins(t *testing.T) {
	src := `const fs = require('fs');
const { exec } = require('child_process');

function fromParam(file) {
  fs.readFileSync(file);
}

function fromEnv() {
  fs.readFileSync(process.env.FILE);
}

function fromCLI() {
  exec(process.argv[2]);
}
`
	report := runOn(t, map[string]string{"origins.js": src}, diffFor("origins.js", 15))
	origins := map[string]Row{}
	for _, row := range report.Rows {
		origins[row.Function] = row
	}
	if row := origins["fromParam"]; row.Origin != "param" || row.Input != "file" {
		t.Errorf("param row = %+v, want origin param input file", row)
	}
	if row := origins["fromEnv"]; row.Origin != "env" || row.Input != "process.env.FILE" {
		t.Errorf("env row = %+v, want origin env input process.env.FILE", row)
	}
	if row := origins["fromCLI"]; row.Origin != "cli" || row.Input != "process.argv" {
		t.Errorf("cli row = %+v, want origin cli input process.argv", row)
	}
}

// TestRunTreatsUnlexableJavaScriptAsUnmeasured keeps a broken file from being reported as clean.
func TestRunTreatsUnlexableJavaScriptAsUnmeasured(t *testing.T) {
	_, err := Run(context.Background(), Options{
		Cwd:  "/repo",
		Deps: fakeDeps(map[string]string{"broken.js": "const s = 'unterminated\nfs.readFileSync(p);\n"}, diffFor("broken.js", 2)),
	})
	if !errors.Is(err, ErrUnusable) {
		t.Fatalf("Run() err = %v, want ErrUnusable", err)
	}
}

// TestRunReadsTypeScriptArrowReturnTypes keeps the parameters and the name of an arrow whose return
// type sits between the parameter list and the arrow.
func TestRunReadsTypeScriptArrowReturnTypes(t *testing.T) {
	src := `import { execSync } from 'child_process';

const handler = (req: Req): void => {
  const v = req.query.q;
  execSync(v);
};

const promiseHandler = (req: Req): Promise<void> => {
  db.query(req.body.q);
};

const asyncHandler = async (req: Req): Promise<Res> => {
  fs.readFileSync(req.query.file);
};
`
	report := runOn(t, map[string]string{"handlers.ts": src}, diffFor("handlers.ts", 14))
	by := map[string]Row{}
	for _, row := range report.Rows {
		by[row.Function] = row
	}
	for _, want := range []struct{ fn, kind, input string }{
		{"handler", SinkExec, "req.query.q"},
		{"promiseHandler", SinkSQL, "req.body.q"},
		{"asyncHandler", SinkFilesystemPath, "req.query.file"},
	} {
		row, ok := by[want.fn]
		if !ok {
			t.Errorf("missing function %q; rows=%+v", want.fn, report.Rows)
			continue
		}
		if row.SinkKind != want.kind || row.Input != want.input {
			t.Errorf("%s row = %+v, want %s on %s", want.fn, row, want.kind, want.input)
		}
	}
}

// TestRunSkipsTypeScriptParameterDecorators reads the parameter a decorator wraps, not the decorator.
func TestRunSkipsTypeScriptParameterDecorators(t *testing.T) {
	src := `const arrowHandler = (@Req() req, @Res() res) => {
  fs.readFileSync(req.query.path);
};

class Users {
  methodHandler(@Req() req) {
    execSync(req.query.cmd);
  }
}

const bodyHandler = (@Body() payload: Payload) => {
  fs.readFileSync(payload.path);
};
`
	report := runOn(t, map[string]string{"decorated.ts": src}, diffFor("decorated.ts", 12))
	by := map[string]Row{}
	for _, row := range report.Rows {
		by[row.Function] = row
	}
	if row, ok := by["arrowHandler"]; !ok || row.SinkKind != SinkFilesystemPath || row.Input != "req.query.path" {
		t.Errorf("arrowHandler row = %+v (present %t), want filesystem-path on req.query.path", row, ok)
	}
	if row, ok := by["methodHandler"]; !ok || row.SinkKind != SinkExec || row.Input != "req.query.cmd" {
		t.Errorf("methodHandler row = %+v (present %t), want exec on req.query.cmd", row, ok)
	}
	if row, ok := by["bodyHandler"]; !ok || row.SinkKind != SinkFilesystemPath || row.Input != "payload" || row.Origin != "param" {
		t.Errorf("bodyHandler row = %+v (present %t), want filesystem-path on the typed decorated param payload", row, ok)
	}
}

// TestRunSeparatesArrowReturnTypesFromTernaryColons decides an arrow's signature from the `:` that
// separates the parameter list from the return type, never from the token before `=>`: a group after
// that colon is a return type, a group before a ternary's colon is not a parameter list, and a bare
// identifier before `=>` stays the shorthand parameter it is. The plain `: void` and `: Promise<void>`
// shapes are pinned by TestRunReadsTypeScriptArrowReturnTypes.
func TestRunSeparatesArrowReturnTypesFromTernaryColons(t *testing.T) {
	src := `const fs = require('fs');

const factory = (req: Req): (() => void) => {
  const p = req.query.p;
  fs.readFileSync(p);
};

function choose(flag, req) {
  const first = flag ? (0) : p => {
    fs.readFileSync(p);
  };
  const second = flag ? (a) : p => {
    fs.readFileSync(p);
  };
}

const plain = x => {
  fs.readFileSync(x);
};

const parenthesized = (a) => {
  fs.readFileSync(a);
};

const keyed = {
  a: (x) => {
    fs.readFileSync(x);
  },
};
`
	report := runOn(t, map[string]string{"arrows.ts": src}, diffFor("arrows.ts", 29))
	if row := rowFor(report, "factory"); row == nil {
		t.Fatalf("missing factory row; rows=%+v", report.Rows)
	} else if row.Input != "req.query.p" || row.Origin != "http" || row.SinkKind != SinkFilesystemPath {
		t.Errorf("factory row = %+v, want filesystem-path on req.query.p", row)
	}
	anonymous := 0
	for _, row := range report.Rows {
		if row.Function != "<anonymous>" {
			continue
		}
		anonymous++
		if row.Input != "p" || row.Origin != "param" {
			t.Errorf("ternary arrow row = %+v, want the shorthand parameter p", row)
		}
	}
	if anonymous != 2 {
		t.Errorf("ternary arrows produced %d rows, want 2 for the shorthand parameter p; rows=%+v", anonymous, report.Rows)
	}
	for _, want := range []struct{ fn, input string }{
		{"plain", "x"},
		{"parenthesized", "a"},
		{"a", "x"},
	} {
		row := rowFor(report, want.fn)
		if row == nil {
			t.Errorf("missing %s row; rows=%+v", want.fn, report.Rows)
			continue
		}
		if row.Input != want.input || row.Origin != "param" {
			t.Errorf("%s row = %+v, want the parameter %s", want.fn, row, want.input)
		}
	}
}

// rowFor returns the first row of a function, or nil.
func rowFor(report Report, function string) *Row {
	for i := range report.Rows {
		if report.Rows[i].Function == function {
			return &report.Rows[i]
		}
	}
	return nil
}

// TestRunScansManyArrowsQuickly bounds the backward scan from an arrow to its parameters: a flat list
// of 20k shorthand arrows used to take tens of seconds because every arrow rescanned the whole list.
func TestRunScansManyArrowsQuickly(t *testing.T) {
	var src strings.Builder
	src.WriteString("const handlers = [\n")
	for i := 0; i < 20000; i++ {
		fmt.Fprintf(&src, "  x%d => x%d,\n", i, i)
	}
	src.WriteString("];\n")
	start := time.Now()
	report := runOn(t, map[string]string{"many.js": src.String()}, diffFor("many.js", 20002))
	elapsed := time.Since(start)
	if len(report.Rows) != 0 {
		t.Fatalf("expected no rows from arrows without a sink, got %d", len(report.Rows))
	}
	if elapsed > 2*time.Second {
		t.Fatalf("20k arrows took %v, want well under 2s", elapsed)
	}
}

// TestRunReadsDecoratedClassMethods skips the decorator above a class member: it used to hide the
// member and its body from the inventory, so an unguarded sink in it exited 0.
func TestRunReadsDecoratedClassMethods(t *testing.T) {
	src := `const fs = require('fs');
const { execSync } = require('child_process');

class Users {
  @Get('/list')
  handler(req) {
    const p = req.query.p;
    fs.readFileSync(p);
  }

  @Post('/save')
  @Logged()
  save(@Body() body) {
    execSync(body.cmd);
  }

  @Plain
  health() {
    return true;
  }
}
`
	report := runOn(t, map[string]string{"controller.ts": src}, diffFor("controller.ts", 20))
	for _, want := range []struct {
		fn, kind, input string
	}{
		{"handler", SinkFilesystemPath, "req.query.p"},
		{"save", SinkExec, "body"},
	} {
		row := rowFor(report, want.fn)
		if row == nil {
			t.Errorf("missing decorated method %q; rows=%+v", want.fn, report.Rows)
			continue
		}
		if row.SinkKind != want.kind || row.Input != want.input {
			t.Errorf("%s row = %+v, want %s on %s", want.fn, row, want.kind, want.input)
		}
		if row.Guarded {
			t.Errorf("%s row = %+v, want unguarded", want.fn, row)
		}
	}
}

// TestRunReadsArrowParamListsAfterGenericsAndKeywords covers the positions a parameter list sits in
// besides `=` and a statement start: after a generic parameter list, after `export default`, and
// after another arrow. Each shape used to lose the function entirely, and a return type could be
// bound as the shorthand parameter instead.
func TestRunReadsArrowParamListsAfterGenericsAndKeywords(t *testing.T) {
	src := `import fs from 'fs';

const h = <T>(x: T): T => fs.readFileSync(x);

const pair = <T, U>(x: T): U => fs.readFileSync(x);

const bounded = <T extends object>(x: T): T => {
  fs.readFileSync(x);
};

const voided = <T>(x: T): void => {
  fs.readFileSync(x);
};

export default (req: Req): void => {
  fs.readFileSync(req.query.p);
};

const chained = a => (b: T): T => fs.readFileSync(b);
`
	report := runOn(t, map[string]string{"generics.ts": src}, diffFor("generics.ts", 21))
	for _, w := range []struct{ fn, input, origin string }{
		{"h", "x", "param"},
		{"pair", "x", "param"},
		{"bounded", "x", "param"},
		{"voided", "x", "param"},
		{"<anonymous>", "req.query.p", "http"},
		{"<anonymous>", "b", "param"},
	} {
		row := rowOn(report, w.fn, w.input)
		if row == nil {
			t.Errorf("missing %s row on %s; rows=%+v", w.fn, w.input, report.Rows)
			continue
		}
		if row.SinkKind != SinkFilesystemPath || row.Origin != w.origin {
			t.Errorf("%s row on %s = %+v, want filesystem-path from %s", w.fn, w.input, row, w.origin)
		}
	}
	for _, row := range report.Rows {
		if row.Input == "T" || row.Input == "U" {
			t.Errorf("row %+v binds the return type as the parameter", row)
		}
	}
}

// TestRunReadsTemplateInterpolationAcrossArrowBodies keeps a comma inside `${...}` from ending a
// concise arrow body: the interpolation holds code, so its first comma must not cut the body short
// and hand the sink to the enclosing function.
func TestRunReadsTemplateInterpolationAcrossArrowBodies(t *testing.T) {
	src := "const fs = require('fs');\n\n" +
		"const h = (req) => `${a, fs.readFileSync(req.query.p)}`;\n\n" +
		"function outer(req) {\n" +
		"  const inner = (req) => `${req.query.a, fs.readFileSync(req.query.p)}`;\n" +
		"  fs.readFileSync(req.query.o);\n" +
		"}\n"
	report := runOn(t, map[string]string{"templates.js": src}, diffFor("templates.js", 8))
	for _, w := range []struct{ fn, input string }{
		{"h", "req.query.p"},
		{"inner", "req.query.p"},
		{"outer", "req.query.o"},
	} {
		row := rowOn(report, w.fn, w.input)
		if row == nil {
			t.Errorf("missing %s row on %s; rows=%+v", w.fn, w.input, report.Rows)
			continue
		}
		if row.SinkKind != SinkFilesystemPath {
			t.Errorf("%s row = %+v, want filesystem-path", w.fn, row)
		}
	}
}

// TestRunKeepsTemplateLedArrowBodiesConcise keeps `${` from reading as a block brace: a template
// interpolation used to lex as a real `{`, so jsArrow took the first hole's `}` as the end of the
// body and every sink after it belonged to no function.
func TestRunKeepsTemplateLedArrowBodiesConcise(t *testing.T) {
	src := "const fs = require('fs');\n" +
		"const { exec } = require('child_process');\n" +
		"\n" +
		"const holes = (req) => `${req.query.a}${fs.readFileSync(req.query.p)}`;\n" +
		"\n" +
		"const concat = (req) => `${req.query.a}` + fs.readFileSync(req.query.p);\n" +
		"\n" +
		"const called = (req) => `${req.query.a}`.concat(fs.readFileSync(req.query.p));\n" +
		"\n" +
		"const replaced = (req) => `${req.query.a}`.replace(/x/, fs.readFileSync(req.query.p));\n" +
		"\n" +
		"const upper = (req) => `${req.query.a}`.toUpperCase() + fs.readFileSync(req.query.p);\n" +
		"\n" +
		"const mixed = (req) => `hello ${req.query.a} and ${fs.readFileSync(req.query.p)}`;\n" +
		"\n" +
		"const run = (req) => `${process.env.PREFIX}${exec(req.query.cmd)}`;\n" +
		"\n" +
		"const queried = (req) => db.query(`SELECT a FROM t WHERE x = '${req.query.a, req.query.b}'`);\n"
	report := runOn(t, map[string]string{"led.js": src}, diffFor("led.js", 20))
	for _, w := range []struct{ fn, input, kind string }{
		{"holes", "req.query.p", SinkFilesystemPath},
		{"concat", "req.query.p", SinkFilesystemPath},
		{"called", "req.query.p", SinkFilesystemPath},
		{"replaced", "req.query.p", SinkFilesystemPath},
		{"upper", "req.query.p", SinkFilesystemPath},
		{"mixed", "req.query.p", SinkFilesystemPath},
		{"run", "req.query.cmd", SinkExec},
		// A comma inside a hole must not split the argument around it either.
		{"queried", "req.query.a", SinkSQL},
		{"queried", "req.query.b", SinkSQL},
	} {
		row := rowOn(report, w.fn, w.input)
		if row == nil {
			t.Errorf("missing %s row on %s; rows=%+v", w.fn, w.input, report.Rows)
			continue
		}
		if row.SinkKind != w.kind {
			t.Errorf("%s row = %+v, want %s", w.fn, row, w.kind)
		}
	}
}

// TestRunDoesNotFollowANestedArrowToItsEnclosingParameter pins the limit the README names: taint does not
// cross a function boundary, so a sink in a nested arrow is not followed even when it sits in a template
// hole and reads the enclosing function's parameter.
func TestRunDoesNotFollowANestedArrowToItsEnclosingParameter(t *testing.T) {
	src := "const fs = require('fs');\n" +
		"const outer = (req) => () => `${fs.readFileSync(req.query.p)}`;\n"
	report := runOn(t, map[string]string{"nested.js": src}, diffFor("nested.js", 2))
	if len(report.Rows) != 0 {
		t.Fatalf("rows = %+v, want none: the sink belongs to the nested arrow, which names no parameter", report.Rows)
	}
}

// TestRunReadsTemplateReturnTypes counts `${...}` in a return type as a pair: the `:` inside the hole
// used to read as the colon that separates the parameter list from the type, so the arrow vanished.
func TestRunReadsTemplateReturnTypes(t *testing.T) {
	src := "const fs = require('fs');\n" +
		"const concise = (req: Req): `${string extends string ? 'a' : 'b'}` => fs.readFileSync(req.query.p);\n" +
		"\n" +
		"const blocked = (req: Req): `${string extends string ? 'a' : 'b'}` => {\n" +
		"  fs.readFileSync(req.query.q);\n" +
		"};\n"
	report := runOn(t, map[string]string{"types.ts": src}, diffFor("types.ts", 6))
	for _, want := range []struct{ fn, input string }{
		{"concise", "req.query.p"},
		{"blocked", "req.query.q"},
	} {
		row := rowOn(report, want.fn, want.input)
		if row == nil {
			t.Errorf("missing %s row on %s; rows=%+v", want.fn, want.input, report.Rows)
			continue
		}
		if row.SinkKind != SinkFilesystemPath {
			t.Errorf("%s row = %+v, want filesystem-path", want.fn, row)
		}
	}
}

// TestRunKeepsTemplateHolesOutOfParameterLists keeps a comma inside a hole from splitting a parameter
// default, which used to invent the identifier after the comma as another parameter.
func TestRunKeepsTemplateHolesOutOfParameterLists(t *testing.T) {
	src := "const fs = require('fs');\n" +
		"const invented = (cb = `${x, req}`) => fs.readFileSync(req.query.p);\n" +
		"\n" +
		"const real = (req, cb = `${x, y}`) => fs.readFileSync(req.query.q);\n"
	report := runOn(t, map[string]string{"defaults.js": src}, diffFor("defaults.js", 4))
	if row := rowOn(report, "invented", "req.query.p"); row != nil {
		t.Errorf("invented row = %+v, want none: req is inside a template default, not a parameter", row)
	}
	if row := rowOn(report, "real", "req.query.q"); row == nil {
		t.Errorf("missing real row on req.query.q; rows=%+v", report.Rows)
	}
	toks, reason := lexJS([]byte(src))
	if reason != "" {
		t.Fatalf("lexJS() reason = %q, want none", reason)
	}
	var arrow int
	for i, tok := range toks {
		if tok.is("=>") {
			arrow = i
			break
		}
	}
	p := jsArrowParamListEnd(toks, arrow)
	if p < 0 {
		t.Fatalf("jsArrowParamListEnd() = %d, want the `)` of the parameter list", p)
	}
	if got := jsParamNames(toks, matchingOpen(toks, p), p); len(got) != 1 || got[0] != "cb" {
		t.Errorf("jsParamNames() = %v, want [cb]", got)
	}
}

// TestRunKeepsTemplateHolesOutOfDivisors keeps a comma inside a hole from cutting the divisor the
// arithmetic sink reads.
func TestRunKeepsTemplateHolesOutOfDivisors(t *testing.T) {
	src := "const d = (req) => total / `${a, req.query.q}`;\n"
	report := runOn(t, map[string]string{"div.js": src}, diffFor("div.js", 1))
	row := rowOn(report, "d", "req.query.q")
	if row == nil {
		t.Fatalf("missing d row on req.query.q; rows=%+v", report.Rows)
	}
	if row.SinkKind != SinkArithmetic {
		t.Errorf("d row = %+v, want arithmetic", row)
	}
}

// TestRunNamesAnUnterminatedTemplateInterpolation keeps an unterminated hole from reading as a clean
// file: the lexer used to return no reason, so the file was measured and produced no rows.
func TestRunNamesAnUnterminatedTemplateInterpolation(t *testing.T) {
	broken := "const h = (req) => `${fs.readFileSync(req.query.p) \n"
	_, err := Run(context.Background(), Options{
		Cwd:  "/repo",
		Deps: fakeDeps(map[string]string{"app/broken.js": broken}, diffFor("app/broken.js", 1)),
	})
	if !errors.Is(err, ErrUnusable) {
		t.Fatalf("Run() err = %v, want ErrUnusable", err)
	}
	if !strings.Contains(err.Error(), "app/broken.js") ||
		!strings.Contains(err.Error(), "unterminated template interpolation") {
		t.Errorf("Run() err = %v, want it to name the file and the unterminated interpolation", err)
	}
}

// TestRunNamesAnUnterminatedHoleBesideAGoodFile keeps the good file measured and the broken one named.
func TestRunNamesAnUnterminatedHoleBesideAGoodFile(t *testing.T) {
	diff := diffFor("app/broken.js", 1) + diffFor("app/good.js", 2)
	report := runOn(t, map[string]string{
		"app/broken.js": "const h = (req) => `${fs.readFileSync(req.query.p) \n",
		"app/good.js":   "const fs = require('fs');\nconst read = (req) => fs.readFileSync(req.query.p);\n",
	}, diff)
	if row := rowOn(report, "read", "req.query.p"); row == nil {
		t.Errorf("missing read row on req.query.p; rows=%+v", report.Rows)
	}
	want := "app/broken.js: could not be read (unterminated template interpolation); not measured"
	found := false
	for _, note := range report.NotChecked {
		if note == want {
			found = true
		}
	}
	if !found {
		t.Errorf("NotChecked = %v, want %q", report.NotChecked, want)
	}
}

// TestRunReadsCallsWhoseClosingParenStandsAlone keeps a line break inside a group from ending the
// statement: Prettier writes long calls and multi-line templates this way, and the sink was lost.
func TestRunReadsCallsWhoseClosingParenStandsAlone(t *testing.T) {
	src := "const fs = require('fs');\n" +
		"\n" +
		"function read(req) {\n" +
		"  return fs.readFileSync(\n" +
		"    req.query.p\n" +
		"  );\n" +
		"}\n" +
		"\n" +
		"const query = (req) => {\n" +
		"  const sql = 'SELECT * FROM t WHERE id = ' + req.query.id;\n" +
		"  return db.query(\n" +
		"    sql,\n" +
		"    [req.query.id]\n" +
		"  );\n" +
		"};\n" +
		"\n" +
		"const templated = (req) => db.query(\n" +
		"  `SELECT * FROM t WHERE id = '${req.query.id}'`\n" +
		");\n"
	report := runOn(t, map[string]string{"calls.js": src}, diffFor("calls.js", 19))
	for _, want := range []struct{ fn, input, kind string }{
		{"read", "req.query.p", SinkFilesystemPath},
		{"query", "req.query.id", SinkSQL},
		{"templated", "req.query.id", SinkSQL},
	} {
		row := rowOn(report, want.fn, want.input)
		if row == nil {
			t.Errorf("missing %s row on %s; rows=%+v", want.fn, want.input, report.Rows)
			continue
		}
		if row.SinkKind != want.kind {
			t.Errorf("%s row = %+v, want %s", want.fn, row, want.kind)
		}
	}
}

// TestRunKeepsAGuardWhoseExitIsATemplate counts the hole in a returning template as one group: the
// closing bracket inside it closed the statement, so the block stopped reading as one that leaves the
// function and the guard no longer covered the sink after it.
func TestRunKeepsAGuardWhoseExitIsATemplate(t *testing.T) {
	src := "const fs = require('fs');\n" +
		"\n" +
		"function plainReturn(req) {\n" +
		"  const p = req.query.p;\n" +
		"  if (!p) {\n" +
		"    return `nothing`;\n" +
		"  }\n" +
		"  fs.readFileSync(p);\n" +
		"}\n" +
		"\n" +
		"function holeReturn(req) {\n" +
		"  const q = req.query.q;\n" +
		"  if (!q) {\n" +
		"    return `${fs.readFileSync('/srv/x')}`;\n" +
		"  }\n" +
		"  fs.readFileSync(q);\n" +
		"}\n"
	report := runOn(t, map[string]string{"guard.js": src}, diffFor("guard.js", 18))
	for _, want := range []struct{ fn, input string }{
		{"plainReturn", "req.query.p"},
		{"holeReturn", "req.query.q"},
	} {
		row := rowOn(report, want.fn, want.input)
		if row == nil {
			t.Errorf("missing %s row on %s; rows=%+v", want.fn, want.input, report.Rows)
			continue
		}
		if !row.Guarded {
			t.Errorf("%s row on %s = %+v, want guarded: the if body returns", want.fn, want.input, row)
		}
	}
}

// TestArrowParamListEndKeepsItsFallbackBesideATemplateReturnType pins both ways the `)` of a parameter
// list is found: the walk back from a return type that ends in a template string, and the fallback an
// untyped arrow beside it takes. A template in the type leaves a string token before `=>`, which never
// closes a parameter list, so the walk must be the one that answers there.
func TestArrowParamListEndKeepsItsFallbackBesideATemplateReturnType(t *testing.T) {
	src := "const typed = (req: Req): `${string extends string ? 'a' : 'b'}` => fs.readFileSync(req.query.p);\n" +
		"const untyped = (req) => fs.readFileSync(req.query.q);\n"
	toks, reason := lexJS([]byte(src))
	if reason != "" {
		t.Fatalf("lexJS() reason = %q, want none", reason)
	}
	arrows := 0
	for i, tok := range toks {
		if !tok.is("=>") {
			continue
		}
		arrows++
		p := jsArrowParamListEnd(toks, i)
		if p < 0 {
			t.Fatalf("jsArrowParamListEnd(%d) = %d, want the `)` of the parameter list", i, p)
		}
		if got := jsParamNames(toks, matchingOpen(toks, p), p); len(got) != 1 || got[0] != "req" {
			t.Errorf("jsParamNames() = %v, want [req]", got)
		}
	}
	if arrows != 2 {
		t.Fatalf("arrows = %d, want 2", arrows)
	}
}

// TestStmtEndKeepsASI pins the statement boundaries a line break keeps: a call whose callee ends the
// line is one statement, and a return whose value starts the next line is not.
func TestStmtEndKeepsASI(t *testing.T) {
	toks, reason := lexJS([]byte("a\n(b)\nreturn\nx\n"))
	if reason != "" {
		t.Fatalf("lexJS() reason = %q, want none", reason)
	}
	if got, want := tokText(toks, 0, stmtEnd(toks, 0, len(toks))), "a ( b )"; got != want {
		t.Errorf("stmtEnd(a\\n(b)) = %q, want %q", got, want)
	}
	from := 4
	if !toks[from].word("return") {
		t.Fatalf("token %d = %q, want return", from, toks[from].text)
	}
	if got, want := tokText(toks, from, stmtEnd(toks, from, len(toks))), "return"; got != want {
		t.Errorf("stmtEnd(return\\nx) = %q, want %q", got, want)
	}
}

// TestStmtEndContinuesAcrossEveryContinuationToken pins every token in continuesStatement so
// dropping any entry fails immediately, while a non-continuing token still ends the statement.
func TestStmtEndContinuesAcrossEveryContinuationToken(t *testing.T) {
	cases := []struct {
		token string
		src   string
		want  string
	}{
		{".", "a\n.b\nnext\n", "a . b"},
		{"?.", "a\n?.b\nnext\n", "a ?. b"},
		{"?", "cond\n? a : b\nnext\n", "cond ? a : b"},
		{":", "cond ? a\n: b\nnext\n", "cond ? a : b"},
		{"+", "a\n+ b\nnext\n", "a + b"},
		{"-", "a\n- b\nnext\n", "a - b"},
		{"*", "a\n* b\nnext\n", "a * b"},
		{"/", "a\n/ b\nnext\n", "a / b"},
		{"%", "a\n% b\nnext\n", "a % b"},
		{"**", "a\n** b\nnext\n", "a ** b"},
		{"&&", "a\n&& b\nnext\n", "a && b"},
		{"||", "a\n|| b\nnext\n", "a || b"},
		{"??", "a\n?? b\nnext\n", "a ?? b"},
		{"==", "a\n== b\nnext\n", "a == b"},
		{"===", "a\n=== b\nnext\n", "a === b"},
		{"!=", "a\n!= b\nnext\n", "a != b"},
		{"!==", "a\n!== b\nnext\n", "a !== b"},
		{"<", "a\n< b\nnext\n", "a < b"},
		{">", "a\n> b\nnext\n", "a > b"},
		{"<=", "a\n<= b\nnext\n", "a <= b"},
		{">=", "a\n>= b\nnext\n", "a >= b"},
		{"&", "a\n& b\nnext\n", "a & b"},
		{"|", "a\n| b\nnext\n", "a | b"},
		{"^", "a\n^ b\nnext\n", "a ^ b"},
		{"<<", "a\n<< b\nnext\n", "a << b"},
		{">>", "a\n>> b\nnext\n", "a >> b"},
	}
	covered := make(map[string]bool, len(cases))
	for _, tc := range cases {
		covered[tc.token] = true
		t.Run("continue_"+tc.token, func(t *testing.T) {
			toks, reason := lexJS([]byte(tc.src))
			if reason != "" {
				t.Fatalf("lexJS(%q) reason = %q, want none", tc.src, reason)
			}
			got := tokText(toks, 0, stmtEnd(toks, 0, len(toks)))
			if got != tc.want {
				t.Errorf("stmtEnd(%q) = %q, want %q", tc.src, got, tc.want)
			}
		})
	}
	for tok := range continuesStatement {
		if !covered[tok] {
			t.Errorf("continuesStatement entry %q is not covered by TestStmtEndContinuesAcrossEveryContinuationToken", tok)
		}
	}
	for _, tc := range []struct {
		name string
		src  string
		want string
	}{
		{"ident", "a\nb\n", "a"},
		{"bang", "a\n!b\n", "a"},
		{"increment", "a\n++b\n", "a"},
	} {
		t.Run("break_"+tc.name, func(t *testing.T) {
			toks, reason := lexJS([]byte(tc.src))
			if reason != "" {
				t.Fatalf("lexJS(%q) reason = %q, want none", tc.src, reason)
			}
			got := tokText(toks, 0, stmtEnd(toks, 0, len(toks)))
			if got != tc.want {
				t.Errorf("stmtEnd(%q) = %q, want %q", tc.src, got, tc.want)
			}
		})
	}
}

// TestStmtEndClosingBracketsOnNewLine pins closedGroup across every bracket kind: a closing bracket
// on its own line finishes the group without cutting the statement short, while the statement still
// ends before the next line's unrelated token.
func TestStmtEndClosingBracketsOnNewLine(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{"paren", "f(\n  a\n)\nnext\n", "f ( a )"},
		{"bracket", "arr[\n  i\n]\nnext\n", "arr [ i ]"},
		{"brace", "x = {\n  a\n}\nnext\n", "x = { a }"},
		{"interp", "x = `${a\n}`\nnext\n", "x = ${ a }$ STRING"},
		{"paren_then_same_line_chain", "f(\n  a\n).bar()\nnext\n", "f ( a ) . bar ( )"},
		{"paren_then_next_line_chain", "f(\n  a\n)\n.bar()\nnext\n", "f ( a ) . bar ( )"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			toks, reason := lexJS([]byte(tc.src))
			if reason != "" {
				t.Fatalf("lexJS(%q) reason = %q, want none", tc.src, reason)
			}
			got := tokText(toks, 0, stmtEnd(toks, 0, len(toks)))
			if got != tc.want {
				t.Errorf("stmtEnd(%q) = %q, want %q", tc.src, got, tc.want)
			}
		})
	}
}

// TestRunPinsChainedCallBreakingBeforeDot pins the row shape when a chained call breaks before `.`:
// the row names the full receiver-and-method chain on the receiver's line, including receiver-gated
// sinks and adjacent semicolon-free statements.
func TestRunPinsChainedCallBreakingBeforeDot(t *testing.T) {
	src := `const fs = require('fs')

function load(req) {
  const p = req.query.p
  db
    .query(p)
  fs
    .open(p)
}
`
	report := runOn(t, map[string]string{"chain.js": src}, diffFor("chain.js", 9))
	if len(report.Rows) != 2 {
		t.Fatalf("expected 2 rows, got %+v", report.Rows)
	}
	wantRows := []struct {
		kind string
		sink string
		line int
	}{
		{SinkSQL, "db.query", 5},
		{SinkFilesystemPath, "fs.open", 7},
	}
	for _, want := range wantRows {
		got := rowsOf(report, want.kind)
		if len(got) != 1 {
			t.Fatalf("%s rows = %+v, want 1", want.kind, got)
		}
		row := got[0]
		if row.Sink != want.sink || row.Line != want.line || row.Function != "load" || row.Input != "req.query.p" || row.Guarded {
			t.Errorf("%s row = %+v, want sink=%q line=%d function=load input=req.query.p unguarded", want.kind, row, want.sink, want.line)
		}
	}
}

// TestRunDoesNotWalkClassFieldInitializersOrComputedMemberKeys pins the documented limit that only
// function, arrow and method bodies are walked, and that NotChecked states this blind spot.
func TestRunDoesNotWalkClassFieldInitializersOrComputedMemberKeys(t *testing.T) {
	src := "const fs = require('fs');\n\n" +
		"class Box {\n" +
		"  field = `${fs.readFileSync(process.env.FILE)}`;\n" +
		"  [`${fs.readFileSync(process.env.KEY)}`]() {\n" +
		"    return 1;\n" +
		"  }\n" +
		"  load(req) {\n" +
		"    fs.readFileSync(req.query.p);\n" +
		"  }\n" +
		"}\n\n" +
		"function wrap(req) {\n" +
		"  class Inner {\n" +
		"    field = `${fs.readFileSync(req.query.a)}`;\n" +
		"  }\n" +
		"  return Inner;\n" +
		"}\n"
	report := runOn(t, map[string]string{"fields.js": src}, diffFor("fields.js", 18))
	if len(report.Rows) != 1 {
		t.Fatalf("rows = %+v, want only the load method row", report.Rows)
	}
	if row := report.Rows[0]; row.Function != "load" || row.Input != "req.query.p" || row.SinkKind != SinkFilesystemPath {
		t.Errorf("row = %+v, want load on req.query.p", row)
	}
	notes := strings.Join(report.NotChecked, "\n")
	if !strings.Contains(notes, "class field initializers") || !strings.Contains(notes, "computed class member keys") {
		t.Errorf("NotChecked = %v, want it to state that class field initializers and computed class member keys are not tracked", report.NotChecked)
	}
}

// tokText joins the text of a token span, so a statement boundary can be asserted readably.
func tokText(toks []srcTok, from, to int) string {
	var parts []string
	for _, tok := range toks[from:to] {
		if tok.kind == tokString {
			parts = append(parts, "STRING")
			continue
		}
		parts = append(parts, tok.text)
	}
	return strings.Join(parts, " ")
}

// rowOn returns the first row of one function whose input is input, or nil.
func rowOn(report Report, function, input string) *Row {
	for i := range report.Rows {
		if report.Rows[i].Function == function && report.Rows[i].Input == input {
			return &report.Rows[i]
		}
	}
	return nil
}
