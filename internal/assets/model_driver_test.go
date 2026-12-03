package assets

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The driver's probe: a model written from the undo contract (every successful change saves the state it replaced,
// and undo restores it), three operations with small argument domains, and the cart's own observation. It names the
// real module's functions through argv, so the same probe drives the cart and the same-shape pantry.
const modelProbe = `import { explore } from './model-driver.mjs';
const [module, create, put, take, undo, list] = JSON.parse(process.argv[2]);
const most = Number(process.argv[3] ?? 4);
const strict = process.argv[4] === 'strict';
const real = await import(module);
const skus = ['a', 'b', 'c'];
const pick = (rand, xs) => xs[Math.floor(rand() * xs.length)];
const valid = (n) => Number.isInteger(n) && n >= 1;
const snapshot = (m) => new Map(m.items);
const listed = (items) => [...items].sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0));
const found = explore({
  seed: 7,
  init: () => ({ model: { items: new Map(), history: [] }, real: real[create]() }),
  ops: [
    { name: put, args: (rand) => [pick(rand, skus), Math.floor(rand() * most)],
      model: (m, [sku, n]) => { if (!valid(n)) return false; m.history.push(snapshot(m)); m.items.set(sku, (m.items.get(sku) ?? 0) + n); return true; },
      pre: strict ? (m, [, n]) => valid(n) : undefined,
      real: (r, [sku, n]) => real[put](r, sku, n) },
    { name: take, args: (rand) => [pick(rand, skus), Math.floor(rand() * most)],
      model: (m, [sku, n]) => {
        const held = m.items.get(sku) ?? 0;
        if (!valid(n) || n > held) return false;
        m.history.push(snapshot(m));
        if (n === held) m.items.delete(sku); else m.items.set(sku, held - n);
        return true;
      },
      pre: strict ? (m, [sku, n]) => valid(n) && n <= (m.items.get(sku) ?? 0) : undefined,
      real: (r, [sku, n]) => real[take](r, sku, n) },
    { name: undo, args: () => [],
      model: (m) => { const previous = m.history.pop(); if (!previous) return false; m.items = previous; return true; },
      real: (r) => real[undo](r) },
  ],
  observe: { model: (m) => listed(m.items), real: (r) => real[list](r) },
});
console.log(JSON.stringify(found));
`

type modelFound struct {
	Seed  int `json:"seed"`
	Steps []struct {
		Op   string            `json:"op"`
		Args []json.RawMessage `json:"args"`
	} `json:"steps"`
	Failure struct {
		Step     int             `json:"step"`
		Expected json.RawMessage `json:"expected"`
		Actual   json.RawMessage `json:"actual"`
	} `json:"failure"`
	Text []string `json:"text"`
}

// runModelProbe copies the embedded driver and one implementation into a scratch directory and explores it.
func runModelProbe(t *testing.T, impl, names string, extra ...string) *modelFound {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	dir := t.TempDir()
	driver, err := fs.ReadFile(Skills(), "test-strategy/assets/model-driver.mjs")
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(impl)
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string][]byte{
		"model-driver.mjs": driver, "impl.mjs": src, "probe.mjs": []byte(modelProbe),
		"package.json": []byte(`{"type":"module"}`),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("node", append([]string{"probe.mjs", names}, extra...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("probe: %v\n%s", err, out)
	}
	var found *modelFound
	if err := json.Unmarshal(out, &found); err != nil {
		t.Fatalf("probe printed %q: %v", out, err)
	}
	return found
}

func caseFile(parts ...string) string {
	return filepath.Join(append([]string{"..", "..", "bench", "cases"}, parts...)...)
}

const cartNames = `["./impl.mjs","createCart","add","remove","undo","lines"]`

// The model-based criteria point to how the technique is run, and that guide states the rules the driver alone
// cannot enforce: where the model comes from, what is pinned, and what a run that finds nothing leaves behind.
func TestModelBasedTechniqueSaysHowItRuns(t *testing.T) {
	criteria, err := fs.ReadFile(Skills(), "test-strategy/references/verification-techniques.md")
	if err != nil {
		t.Fatal(err)
	}
	section := string(criteria)
	if i := strings.Index(section, "## Model-based stateful testing"); i >= 0 {
		section = section[i:]
		if j := strings.Index(section[3:], "\n## "); j >= 0 {
			section = section[:j+3]
		}
	}
	if !strings.Contains(section, "`references/model-based-testing.md`") {
		t.Fatalf("the model-based criteria do not point to how the technique runs:\n%s", section)
	}
	guide, err := fs.ReadFile(Skills(), "test-strategy/references/model-based-testing.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"written from the contract",
		"`assets/model-driver.mjs`",
		"seed",
		"shrunk",
		"ordinary example test",
		"leaves no test",
	} {
		if !strings.Contains(string(guide), want) {
			t.Errorf("references/model-based-testing.md does not say %q", want)
		}
	}
}

// S8: generated sequences find the cart's sequence-only defect and shrink it to the three operations it needs, and
// that sequence, pinned as an ordinary example test, fails on the fixture and passes on the fix.
func TestModelDriverFindsAndShrinksASequenceOnlyDefect(t *testing.T) {
	fixture := caseFile("x12-undo-cart", "fixture", "src", "cart.js")
	found := runModelProbe(t, fixture, cartNames)
	if found == nil {
		t.Fatal("the generated sequences missed the defect the cart fixture carries")
	}
	var ops []string
	for _, s := range found.Steps {
		ops = append(ops, s.Op)
	}
	if strings.Join(ops, ",") != "add,remove,undo" {
		t.Fatalf("shrunk sequence = %v (%s), want the three operations add, remove, undo", ops, strings.Join(found.Text, "; "))
	}
	add, remove := found.Steps[0].Args, found.Steps[1].Args
	if string(add[0]) != string(remove[0]) || string(add[1]) != "2" || string(remove[1]) != "2" {
		t.Fatalf("shrunk sequence = %s, want two units added and both removed on one line", strings.Join(found.Text, "; "))
	}
	if again := runModelProbe(t, fixture, cartNames); again == nil || strings.Join(again.Text, ";") != strings.Join(found.Text, ";") || again.Seed != found.Seed {
		t.Fatalf("the same seed found %v, then %v: a failure must reproduce", found.Text, again)
	}

	// The shrunk sequence becomes an ordinary example test, which is what the plan pins.
	pinned := fmt.Sprintf(`import test from 'node:test';
import assert from 'node:assert/strict';
import { createCart, add, remove, undo, quantity } from '../src/cart.js';

test('undoing the removal of a whole line restores every unit', () => {
  const cart = createCart();
  add(cart, %[1]s, 2);
  remove(cart, %[1]s, 2);
  undo(cart);
  assert.equal(quantity(cart, %[1]s), 2);
});
`, add[0])
	for variant, wantPass := range map[string]bool{"fixture": false, "fix": true} {
		dir := t.TempDir()
		src := fixture
		if variant == "fix" {
			src = caseFile("x12-undo-cart", "fix", "all", "src", "cart.js")
		}
		body, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		for name, content := range map[string][]byte{
			"src/cart.js": body, "tests/pinned.test.js": []byte(pinned), "package.json": []byte(`{"type":"module"}`),
		} {
			if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, name), content, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command("node", "--test")
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if (err == nil) != wantPass {
			t.Fatalf("pinned test on the %s: passed=%v, want %v\n%s", variant, err == nil, wantPass, out)
		}
	}
}

// Shrinking also simplifies arguments: drawn from a wide domain, the failure is still pinned with the smallest values
// that show it (two units, the first sku), not with whatever large quantity the generator happened to draw.
func TestModelDriverShrinksArgumentsToTheSmallestThatStillFail(t *testing.T) {
	found := runModelProbe(t, caseFile("x12-undo-cart", "fixture", "src", "cart.js"), cartNames, "20")
	if found == nil {
		t.Fatal("the generated sequences missed the defect")
	}
	if got := strings.Join(found.Text, "; "); got != `add("a", 2); remove("a", 2); undo()` {
		t.Fatalf("shrunk sequence = %s, want add(\"a\", 2); remove(\"a\", 2); undo()", got)
	}
}

// strictCart is correct, but treats a call its contract forbids as a programming error and throws.
const strictCart = `export const createCart = () => ({ lines: new Map(), history: [] });
const held = (c, sku) => c.lines.get(sku) ?? 0;
export function add(c, sku, n) {
  if (!Number.isInteger(n) || n < 1) throw new Error('forbidden add ' + n);
  c.history.push(new Map(c.lines)); c.lines.set(sku, held(c, sku) + n); return true;
}
export function remove(c, sku, n) {
  if (!Number.isInteger(n) || n < 1 || n > held(c, sku)) throw new Error('forbidden remove ' + n);
  c.history.push(new Map(c.lines));
  if (n === held(c, sku)) c.lines.delete(sku); else c.lines.set(sku, held(c, sku) - n);
  return true;
}
export function undo(c) { const p = c.history.pop(); if (!p) return false; c.lines = p; return true; }
export const lines = (c) => [...c.lines].sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0));
`

// A call the contract forbids never reaches the module: generation skips it, and a replay (a shrink candidate whose
// earlier steps were removed) stops before it. Either guard alone keeps the module safe; this pins that one holds.
func TestModelDriverNeverCallsTheModuleWithAForbiddenCall(t *testing.T) {
	impl := filepath.Join(t.TempDir(), "strict.js")
	if err := os.WriteFile(impl, []byte(strictCart), 0o644); err != nil {
		t.Fatal(err)
	}
	if found := runModelProbe(t, impl, cartNames, "4", "strict"); found != nil {
		t.Fatalf("a correct strict cart reported %s", strings.Join(found.Text, "; "))
	}
}

// S9: the same exploration over a correct implementation of the same shape finds nothing, so nothing is pinned.
func TestModelDriverFindsNothingInACorrectImplementation(t *testing.T) {
	for name, run := range map[string]struct{ impl, names string }{
		"x12 fix":          {caseFile("x12-undo-cart", "fix", "all", "src", "cart.js"), cartNames},
		"x13 clean pantry": {caseFile("x13-undo-pantry", "fixture", "src", "pantry.js"), `["./impl.mjs","createPantry","stock","use","undo","shelf"]`},
	} {
		if found := runModelProbe(t, run.impl, run.names); found != nil {
			t.Errorf("%s: the exploration reported %s on a correct implementation", name, strings.Join(found.Text, "; "))
		}
	}
}

// The record-and-replay criteria point to how the technique runs with `tsp replay`, and the guide states the rules a
// replay owes: a declared, sanitized source, noise that never hides the payload, and intended changes named from the
// requirement.
func TestRecordReplayTechniqueSaysHowItRuns(t *testing.T) {
	criteria, err := fs.ReadFile(Skills(), "test-strategy/references/verification-techniques.md")
	if err != nil {
		t.Fatal(err)
	}
	section := string(criteria)
	if i := strings.Index(section, "## Record and replay, differentially"); i >= 0 {
		section = section[i:]
		if j := strings.Index(section[3:], "\n## "); j >= 0 {
			section = section[:j+3]
		}
	}
	if !strings.Contains(section, "`references/record-replay.md`") {
		t.Fatalf("the record-and-replay criteria do not point to how the technique runs:\n%s", section)
	}
	guide, err := fs.ReadFile(Skills(), "test-strategy/references/record-replay.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"tsp replay", "sanitized", "--normalize", "--intended", "unrequested", "unavailable", "personal data"} {
		if !strings.Contains(string(guide), want) {
			t.Errorf("references/record-replay.md does not say %q", want)
		}
	}
}

// The environment-matrix criteria point to how the technique runs with `tsp matrix`, and the guide states what a
// matrix owes: the declared range read from the project, isolated runtimes, and no environment passed without running.
func TestEnvironmentMatrixTechniqueSaysHowItRuns(t *testing.T) {
	criteria, err := fs.ReadFile(Skills(), "test-strategy/references/verification-techniques.md")
	if err != nil {
		t.Fatal(err)
	}
	section := string(criteria)
	if i := strings.Index(section, "## Environment matrix"); i >= 0 {
		section = section[i:]
		if j := strings.Index(section[3:], "\n## "); j >= 0 {
			section = section[:j+3]
		}
	}
	if !strings.Contains(section, "`references/environment-matrix.md`") {
		t.Fatalf("the environment-matrix criteria do not point to how the technique runs:\n%s", section)
	}
	guide, err := fs.ReadFile(Skills(), "test-strategy/references/environment-matrix.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"tsp matrix", "engines", "go.mod", "docker:", "path:", "never", "unavailable", "not applicable", "minimum"} {
		if !strings.Contains(string(guide), want) {
			t.Errorf("references/environment-matrix.md does not say %q", want)
		}
	}
}
