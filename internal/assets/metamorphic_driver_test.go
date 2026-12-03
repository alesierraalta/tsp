package assets

import (
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The probe states the relation the catalog README writes down — adding a filter never returns an item the search
// without it would not, and keeps the order of what remains — and generates source searches with small catalogs.
const metamorphicProbe = `import { checkRelation } from './metamorphic-driver.mjs';
import { search } from './impl.mjs';
const words = ['kettle', 'lamp', 'mug', 'desk'];
const pick = (rand, xs) => xs[Math.floor(rand() * xs.length)];
const item = (rand, i) => ({ id: 'i' + i, title: pick(rand, words), description: pick(rand, words),
  price: 5 + Math.floor(rand() * 40), stock: Math.floor(rand() * 3), category: pick(rand, ['kitchen', 'office']) });
const filters = [{ inStock: true }, { maxPrice: 20 }, { category: 'kitchen' }];
const broken = checkRelation({
  seed: 11,
  relation: 'adding a filter never returns an item the unfiltered search would not, and keeps their order',
  generate: (rand) => ({ items: Array.from({ length: 1 + Math.floor(rand() * 6) }, (_, i) => item(rand, i)), query: pick(rand, words), filters: {} }),
  follow: (source, rand) => ({ ...source, filters: { ...source.filters, ...pick(rand, filters) } }),
  run: (input) => search(input.items, input.query, input.filters),
  holds: (wide, narrow) => narrow.every((id) => wide.includes(id)) && narrow.join() === wide.filter((id) => narrow.includes(id)).join(),
  smaller: function* (input) {
    for (let i = 0; i < input.items.length; i++) yield { ...input, items: input.items.filter((_, j) => j !== i) };
  },
});
console.log(JSON.stringify(broken));
`

type metamorphicBreak struct {
	Seed     int    `json:"seed"`
	Relation string `json:"relation"`
	Source   struct {
		Items []json.RawMessage `json:"items"`
	} `json:"source"`
	Follow struct {
		Filters map[string]any `json:"filters"`
	} `json:"follow"`
	SourceOutput []string `json:"sourceOutput"`
	FollowOutput []string `json:"followOutput"`
}

func runMetamorphicProbe(t *testing.T, impl string) *metamorphicBreak {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	dir := t.TempDir()
	driver, err := fs.ReadFile(Skills(), "test-strategy/assets/metamorphic-driver.mjs")
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(impl)
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string][]byte{
		"metamorphic-driver.mjs": driver, "impl.mjs": src, "probe.mjs": []byte(metamorphicProbe),
		"package.json": []byte(`{"type":"module"}`),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("node", "probe.mjs")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("probe: %v\n%s", err, out)
	}
	var broken *metamorphicBreak
	if err := json.Unmarshal(out, &broken); err != nil {
		t.Fatalf("probe printed %q: %v", out, err)
	}
	return broken
}

// S13: with no oracle for a search's order, the narrowing relation the contract states catches the stricter search
// that returns more, and the pair is shrunk to the one item that shows it.
func TestMetamorphicDriverCatchesAFilterThatWidensResults(t *testing.T) {
	broken := runMetamorphicProbe(t, caseFile("x16-catalog-search", "fixture", "src", "search.js"))
	if broken == nil {
		t.Fatal("the relation held on the catalog fixture, which returns more items once in-stock is added")
	}
	if len(broken.Source.Items) != 1 || broken.Follow.Filters["inStock"] != true {
		t.Fatalf("broken pair = %d items with filters %v, want one item and the in-stock filter", len(broken.Source.Items), broken.Follow.Filters)
	}
	if len(broken.SourceOutput) != 0 || len(broken.FollowOutput) != 1 {
		t.Fatalf("outputs = %v then %v, want nothing without the filter and one item with it", broken.SourceOutput, broken.FollowOutput)
	}
	if !strings.Contains(broken.Relation, "adding a filter") {
		t.Errorf("the break does not name the relation it violates: %q", broken.Relation)
	}
}

// S13: the same relation holds on the corrected search, so nothing is reported and nothing is pinned.
func TestMetamorphicDriverFindsNothingWhenTheRelationHolds(t *testing.T) {
	if broken := runMetamorphicProbe(t, caseFile("x16-catalog-search", "fix", "all", "src", "search.js")); broken != nil {
		t.Fatalf("the relation was reported broken on the corrected search: %+v", broken)
	}
}

// S13: each relation used is written in the plan with its source in the contract. The template carries the table,
// the criteria point to how the technique runs, and the guide forbids a relation taken from today's behaviour.
func TestMetamorphicTechniqueRecordsEachRelationWithItsSource(t *testing.T) {
	template, err := fs.ReadFile(Skills(), "test-strategy/assets/test-plan-template.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(template), "## Metamorphic relations") || !strings.Contains(string(template), "| Relation | Source in the contract |") {
		t.Fatal("the plan template has no Metamorphic relations table naming each relation's source in the contract")
	}
	criteria, err := fs.ReadFile(Skills(), "test-strategy/references/verification-techniques.md")
	if err != nil {
		t.Fatal(err)
	}
	section := string(criteria)
	if i := strings.Index(section, "## Metamorphic relations"); i >= 0 {
		section = section[i:]
		if j := strings.Index(section[3:], "\n## "); j >= 0 {
			section = section[:j+3]
		}
	}
	if !strings.Contains(section, "`references/metamorphic-testing.md`") {
		t.Fatalf("the metamorphic criteria do not point to how the technique runs:\n%s", section)
	}
	guide, err := fs.ReadFile(Skills(), "test-strategy/references/metamorphic-testing.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"`assets/metamorphic-driver.mjs`", "Source in the contract", "today's behaviour", "not-applicable", "oracle", "seed", "shrunk"} {
		if !strings.Contains(string(guide), want) {
			t.Errorf("references/metamorphic-testing.md does not say %q", want)
		}
	}
}
