package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// impactRepo is a two-commit repository: the base has a price helper returning units and two callers, and HEAD
// changes the helper to return cents without touching either caller. invoice.js still treats the answer as units.
func impactRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	write := func(name, body string) {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.test"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write("src/price.js", "export function parseAmount(text) {\n  return Number(text);\n}\n")
	write("src/invoice.js", "import { parseAmount } from './price.js';\n\nexport function invoiceTotal(lines) {\n  return lines.reduce((sum, line) => sum + parseAmount(line), 0).toFixed(2);\n}\n")
	write("src/report.js", "import { parseAmount } from './price.js';\n\nexport function largest(lines) {\n  return Math.max(...lines.map(parseAmount));\n}\n")
	write("src/unrelated.js", "export function greet(name) {\n  return 'hi ' + name;\n}\n")
	write("tests/price.test.js", "import { parseAmount } from '../src/price.js';\n\nexport function checkParse() {\n  return parseAmount('1');\n}\n")
	git("init", "-q")
	git("add", "-A")
	git("commit", "-qm", "base")
	write("src/price.js", "export function parseAmount(text) {\n  return Math.round(Number(text) * 100);\n}\n")
	git("commit", "-qam", "amounts in cents")
	return dir
}

type impactReport struct {
	Source  string   `json:"source"`
	Changed []string `json:"changed"`
	Rows    []struct {
		Symbol    string `json:"symbol"`
		File      string `json:"file"`
		Line      int    `json:"line"`
		Of        string `json:"of"`
		Unchanged bool   `json:"unchanged"`
		Checked   bool   `json:"checked"`
	} `json:"dependants"`
}

func impactCLI(t *testing.T, dir, bin string, args ...string) (impactReport, int, string) {
	t.Helper()
	out, code := runCLIAt(t, dir, bin, append([]string{"impact", "--json"}, args...)...)
	var r impactReport
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("impact --json printed no report (exit %d): %s", code, out)
	}
	return r, code, out
}

// S14: the helper the change touched is named, both unchanged callers are listed as its dependants, and nothing that
// does not depend on it is.
func TestImpactListsTheUnchangedCallersOfAChangedHelper(t *testing.T) {
	bin := buildCLI(t)
	dir := impactRepo(t)
	r, _, out := impactCLI(t, dir, bin, "--base", "HEAD~1")
	if strings.Join(r.Changed, ",") != "parseAmount" {
		t.Fatalf("changed = %v, want parseAmount\n%s", r.Changed, out)
	}
	got := map[string]bool{}
	for _, row := range r.Rows {
		got[row.Symbol] = true
		if row.Of != "parseAmount" || !row.Unchanged {
			t.Errorf("dependant %+v: want an unchanged caller of parseAmount", row)
		}
	}
	if !got["invoiceTotal"] || !got["largest"] || got["greet"] || len(r.Rows) != 2 {
		t.Fatalf("dependants = %+v, want exactly invoiceTotal and largest\n%s", r.Rows, out)
	}
}

// S14: the report separates the dependants a run checked from those it did not, and owes the unchecked ones.
func TestImpactReportsCheckedAndUncheckedDependants(t *testing.T) {
	bin := buildCLI(t)
	dir := impactRepo(t)
	checked := filepath.Join(t.TempDir(), "checked.txt")
	if err := os.WriteFile(checked, []byte("invoiceTotal\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, code, out := impactCLI(t, dir, bin, "--base", "HEAD~1", "--checked", checked)
	for _, row := range r.Rows {
		if row.Checked != (row.Symbol == "invoiceTotal") {
			t.Errorf("%s: checked = %v", row.Symbol, row.Checked)
		}
	}
	if code != 1 {
		t.Fatalf("exit %d with largest still unchecked, want 1\n%s", code, out)
	}
	if err := os.WriteFile(checked, []byte("invoiceTotal\nlargest\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code, out = impactCLI(t, dir, bin, "--base", "HEAD~1", "--checked", checked); code != 0 {
		t.Fatalf("exit %d with every dependant checked, want 0\n%s", code, out)
	}
}

// Two dependants can share a name. A bare name in --checked marks one only when no other dependant shares it;
// path:name marks exactly that one, so a homonym nobody probed is never reported checked.
func TestImpactCheckedNamesOneDependantAmongHomonyms(t *testing.T) {
	bin := buildCLI(t)
	dir := impactRepo(t)
	summary := "import { parseAmount } from './price.js';\n\nexport function largest(lines) {\n  return lines.map(parseAmount).sort()[0];\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "src", "summary.js"), []byte(summary), 0o644); err != nil {
		t.Fatal(err)
	}
	checked := filepath.Join(t.TempDir(), "checked.txt")
	for list, want := range map[string]map[string]bool{
		"largest\n":               {"src/report.js": false, "src/summary.js": false},
		"src/report.js:largest\n": {"src/report.js": true, "src/summary.js": false},
	} {
		if err := os.WriteFile(checked, []byte(list), 0o644); err != nil {
			t.Fatal(err)
		}
		r, _, out := impactCLI(t, dir, bin, "--base", "HEAD~1", "--checked", checked)
		for _, row := range r.Rows {
			if row.Symbol == "largest" && row.Checked != want[row.File] {
				t.Errorf("--checked %q: %s:%s checked = %v, want %v\n%s", strings.TrimSpace(list), row.File, row.Symbol, row.Checked, want[row.File], out)
			}
		}
	}
}

// One caller of two changed helpers is one dependant, not a homonym: its bare name in --checked still marks it.
func TestImpactCheckedBareNameMarksACallerOfSeveralChangedSymbols(t *testing.T) {
	bin := buildCLI(t)
	dir := t.TempDir()
	write := func(name, body string) {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.test"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write("src/price.js", "export function parseAmount(t) {\n  return Number(t);\n}\n\nexport function format(n) {\n  return String(n);\n}\n")
	write("src/invoice.js", "import { parseAmount, format } from './price.js';\n\nexport function invoiceTotal(lines) {\n  return format(lines.map(parseAmount).reduce((a, b) => a + b, 0));\n}\n")
	git("init", "-q")
	git("add", "-A")
	git("commit", "-qm", "base")
	write("src/price.js", "export function parseAmount(t) {\n  return Math.round(Number(t) * 100);\n}\n\nexport function format(n) {\n  return (n / 100).toFixed(2);\n}\n")
	git("commit", "-qam", "cents")
	checked := filepath.Join(t.TempDir(), "checked.txt")
	if err := os.WriteFile(checked, []byte("invoiceTotal\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, code, out := impactCLI(t, dir, bin, "--base", "HEAD~1", "--checked", checked)
	if len(r.Rows) != 2 {
		t.Fatalf("rows = %+v, want invoiceTotal once per changed helper\n%s", r.Rows, out)
	}
	for _, row := range r.Rows {
		if !row.Checked {
			t.Errorf("%s (of %s) is the only invoiceTotal, so its bare name marks it: %+v", row.Symbol, row.Of, row)
		}
	}
	if code != 0 {
		t.Fatalf("exit %d with the one dependant checked, want 0\n%s", code, out)
	}
}

// S14: without a dependency graph the text-search fallback is used, and the report says so.
func TestImpactSaysWhenItFellBackToTextSearch(t *testing.T) {
	bin := buildCLI(t)
	dir := impactRepo(t)
	r, _, out := impactCLI(t, dir, bin, "--base", "HEAD~1")
	if !strings.HasPrefix(r.Source, "text search") || !strings.Contains(r.Source, "no CodeGraph index") {
		t.Fatalf("source = %q, want the fallback named\n%s", r.Source, out)
	}
}

// S14 on the bench case: release 2.0 of x17 changed parseAmount to cents and edited report.js with it; invoice.js
// was never touched. Rebuilt as base (release 1.x) and HEAD (the fixture), the impact report puts invoiceTotal, the
// unchanged caller, first, and probing it finds the defect.
func TestImpactLeadsToTheUnchangedCallerThatCarriesTheDefect(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	bin := buildCLI(t)
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("..", "..", "bench", "cases", "x17-cents-helper", "fixture"))); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.test"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	release2 := map[string][]byte{}
	for _, f := range []string{"src/price.js", "src/report.js"} {
		body, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			t.Fatal(err)
		}
		release2[f] = body
	}
	release1 := map[string]string{
		"src/price.js":  "// Amounts as the payment provider sends them: decimal strings.\n\nexport function parseAmount(text) {\n  return Number(text);\n}\n",
		"src/report.js": "import { parseAmount } from './price.js';\n\nexport function largest(lines) {\n  return Math.max(...lines.map(parseAmount)).toFixed(2);\n}\n",
	}
	for f, body := range release1 {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	git("add", "-A")
	git("commit", "-qm", "release 1.x")
	for f, body := range release2 {
		if err := os.WriteFile(filepath.Join(dir, f), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("commit", "-qam", "release 2.0: amounts in cents")

	r, _, out := impactCLI(t, dir, bin, "--base", "HEAD~1")
	if len(r.Rows) == 0 || r.Rows[0].Symbol != "invoiceTotal" || !r.Rows[0].Unchanged || r.Rows[0].Of != "parseAmount" {
		t.Fatalf("first dependant = %+v, want invoiceTotal, the unchanged caller of parseAmount\n%s", r.Rows, out)
	}
	probe := exec.Command("node", "--input-type=module", "-e", `import { invoiceTotal } from "./src/invoice.js"; console.log(invoiceTotal(["12.50", "0.99"]))`)
	probe.Dir = dir
	got, err := probe.Output()
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(got)) != "1349.00" {
		t.Fatalf("probing the first dependant printed %q; the defect is a total a hundred times too large", got)
	}
}

// With a CodeGraph index, its callers are the dependants and the report names the graph as the source.
func TestImpactUsesTheCodeGraphIndexWhenThereIsOne(t *testing.T) {
	bin := buildCLI(t)
	dir := impactRepo(t)
	if err := os.Mkdir(filepath.Join(dir, ".codegraph"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".codegraph", "codegraph.db"), []byte("index"), 0o644); err != nil {
		t.Fatal(err)
	}
	fake := t.TempDir()
	script := `#!/bin/sh
echo '{"definitions":[{"callers":[{"name":"invoiceTotal","filePath":"src/invoice.js","startLine":3},{"name":"checkParse","filePath":"tests/price.test.js","startLine":3}]}]}'
`
	if err := os.WriteFile(filepath.Join(fake, "codegraph"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fake+string(os.PathListSeparator)+os.Getenv("PATH"))
	r, _, out := impactCLI(t, dir, bin, "--base", "HEAD~1")
	if !strings.HasPrefix(r.Source, "codegraph") || len(r.Rows) != 1 || r.Rows[0].Symbol != "invoiceTotal" {
		t.Fatalf("source %q, rows %+v; want the graph's one production caller, and no test file\n%s", r.Source, r.Rows, out)
	}
}

// A new file the change adds but has not committed yet is part of the change: its functions are changed symbols.
func TestImpactReadsUntrackedNewFiles(t *testing.T) {
	bin := buildCLI(t)
	dir := impactRepo(t)
	extra := "import { parseAmount } from './price.js';\n\nexport function extraTotal(lines) {\n  return lines.map(parseAmount);\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "src", "extra.js"), []byte(extra), 0o644); err != nil {
		t.Fatal(err)
	}
	r, _, out := impactCLI(t, dir, bin, "--base", "HEAD~1")
	if !strings.Contains(strings.Join(r.Changed, ","), "extraTotal") {
		t.Fatalf("changed = %v, want the untracked new function extraTotal\n%s", r.Changed, out)
	}
	var found bool
	for _, row := range r.Rows {
		if row.Symbol == "extraTotal" {
			found = true
			if row.Unchanged {
				t.Errorf("extraTotal is new in this change, so it is not an unchanged caller: %+v", row)
			}
		}
	}
	if !found {
		t.Fatalf("the untracked extraTotal calls parseAmount but is not listed as its dependant: %+v\n%s", r.Rows, out)
	}
}

// goImpactRepo has two Go modules: pkg holds a changed unexported helper and a table edited outside any function;
// other/ is a separate module with its own function of the same name, which no change can reach.
func goImpactRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	write := func(name, body string) {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.test"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write("pkg/helper.go", "package pkg\n\nfunc scale(n int) int {\n\treturn n\n}\n\nfunc Total(xs []int) int {\n\tsum := 0\n\tfor _, x := range xs {\n\t\tsum += scale(x)\n\t}\n\treturn sum\n}\n\nvar names = []string{\"a\"}\n")
	write("pkg/doc.go", "package pkg\n\n// Doc explains that scale is applied to every amount.\nfunc Doc() string {\n\treturn \"scale(n) multiplies\"\n}\n")
	write("other/go.mod", "module other\n")
	write("other/other.go", "package other\n\nfunc scale(n int) int {\n\treturn n * 2\n}\n\nfunc Use() int {\n\treturn scale(1)\n}\n")
	git("init", "-q")
	git("add", "-A")
	git("commit", "-qm", "base")
	write("pkg/helper.go", "package pkg\n\nfunc scale(n int) int {\n\treturn n * 100\n}\n\nfunc Total(xs []int) int {\n\tsum := 0\n\tfor _, x := range xs {\n\t\tsum += scale(x)\n\t}\n\treturn sum\n}\n\nvar names = []string{\"a\", \"b\"}\n")
	git("commit", "-qam", "scale in hundredths")
	return dir
}

// A line edited outside any function is no function's change, and a same-named function in another module is not a
// caller: only Total, in scale's own package, depends on the changed scale.
func TestImpactAttributesChangesAndCallersToTheRightCode(t *testing.T) {
	bin := buildCLI(t)
	dir := goImpactRepo(t)
	r, _, out := impactCLI(t, dir, bin, "--base", "HEAD~1")
	if strings.Join(r.Changed, ",") != "scale" {
		t.Fatalf("changed = %v, want only scale: the edited table sits outside every function\n%s", r.Changed, out)
	}
	if len(r.Rows) != 1 || r.Rows[0].Symbol != "Total" || r.Rows[0].File != "pkg/helper.go" {
		t.Fatalf("dependants = %+v, want only Total in pkg: other/ is another module with its own scale\n%s", r.Rows, out)
	}
}

// An exported Go name is reached from another package only qualified by its package (pkg.Exit), so os.Exit in the same
// module is no caller; and a JavaScript file in another package.json package is another project, whatever it imports.
func TestImpactKeepsCallersToTheSymbolsOwnPackage(t *testing.T) {
	bin := buildCLI(t)
	dir := t.TempDir()
	write := func(name, body string) {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.test"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write("go.mod", "module x\n")
	write("pkg/a.go", "package pkg\n\nfunc Exit() int {\n\treturn 1\n}\n")
	write("cmd/app/main.go", "package main\n\nimport (\n\t\"os\"\n\n\t\"x/pkg\"\n)\n\nfunc main() {\n\tos.Exit(pkg.Exit())\n}\n")
	write("cmd/app/aux.go", "package main\n\nimport \"os\"\n\nfunc quit() {\n\tos.Exit(0)\n}\n")
	write("fixtures/app/go.mod", "module app\n")
	write("fixtures/app/pkg/a.go", "package pkg\n\nfunc Exit() int {\n\treturn 0\n}\n")
	write("fixtures/app/main.go", "package main\n\nimport \"app/pkg\"\n\nfunc run() int {\n\treturn pkg.Exit()\n}\n")
	write("web/package.json", `{"name":"web"}`)
	write("web/price.js", "export function format(n) {\n  return String(n);\n}\n")
	write("shop/package.json", `{"name":"shop"}`)
	write("shop/util.js", "export function format(n) {\n  return n.toFixed(2);\n}\n")
	write("shop/table.js", "import { format } from './util.js';\n\nexport function cell(n) {\n  return format(n);\n}\n")
	write("web/page.js", "import { format } from './price.js';\n\nexport function render(n) {\n  return format(n);\n}\n")
	git("init", "-q")
	git("add", "-A")
	git("commit", "-qm", "base")
	write("pkg/a.go", "package pkg\n\nfunc Exit() int {\n\treturn 2\n}\n")
	write("web/price.js", "export function format(n) {\n  return n.toFixed(1);\n}\n")
	git("commit", "-qam", "change both")
	r, _, out := impactCLI(t, dir, bin, "--base", "HEAD~1")
	got := map[string]string{}
	for _, row := range r.Rows {
		got[row.Symbol] = row.Of
	}
	if len(r.Rows) != 2 || got["main"] != "Exit" || got["render"] != "format" {
		t.Fatalf("dependants = %+v, want main (pkg.Exit) and render (web's format) only\n%s", r.Rows, out)
	}
}

// A change to a caller itself is not reported as an unchanged dependant: the diff already shows it.
func TestImpactRanksUnchangedCallersFirst(t *testing.T) {
	bin := buildCLI(t)
	dir := impactRepo(t)
	invoice := filepath.Join(dir, "src", "invoice.js")
	body, err := os.ReadFile(invoice)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(invoice, []byte(strings.Replace(string(body), ".toFixed(2)", ".toFixed(2) + ''", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	r, _, out := impactCLI(t, dir, bin, "--base", "HEAD~1")
	if len(r.Rows) != 2 || r.Rows[0].Symbol != "largest" || !r.Rows[0].Unchanged {
		t.Fatalf("dependants = %+v, want the unchanged caller largest first, ahead of the edited invoiceTotal\n%s", r.Rows, out)
	}
	if r.Rows[1].Symbol != "invoiceTotal" || r.Rows[1].Unchanged {
		t.Fatalf("second dependant = %+v, want invoiceTotal marked as changed by this diff\n%s", r.Rows[1], out)
	}
}

// A repository can track .codegraph/.gitignore, so the directory exists in every clone while no index was ever built.
// Then the graph is not asked, and the report says the index is missing rather than that CodeGraph failed.
func TestImpactWithoutABuiltIndexUsesTextSearch(t *testing.T) {
	bin := buildCLI(t)
	dir := impactRepo(t)
	if err := os.Mkdir(filepath.Join(dir, ".codegraph"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".codegraph", ".gitignore"), []byte("*\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fake := t.TempDir()
	if err := os.WriteFile(filepath.Join(fake, "codegraph"), []byte("#!/bin/sh\necho 'CodeGraph not initialized'\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fake+string(os.PathListSeparator)+os.Getenv("PATH"))
	r, _, out := impactCLI(t, dir, bin, "--base", "HEAD~1")
	if !strings.Contains(r.Source, "no CodeGraph index") || strings.Contains(r.Source, "failed") || len(r.Rows) == 0 {
		t.Fatalf("source %q, rows %d; want the text search named with no CodeGraph index\n%s", r.Source, len(r.Rows), out)
	}
}
