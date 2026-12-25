package findings_test

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/findings"
)

const (
	addSum  = "package sample\nfunc Add(a, b int) int { return a + b }\nfunc Flag() int { return 0 }\n"
	addDiff = "package sample\nfunc Add(a, b int) int { return a - b }\nfunc Flag() int { return 0 }\n"
	parent  = "example.invalid/sample.TestAdd"
)

func addTable(rows, after string) string {
	return "package sample\nimport \"testing\"\nfunc TestAdd(t *testing.T) {\n" +
		"for _, c := range []struct{ name string; a, b, want int }{" + rows + "} {\n" +
		"t.Run(c.name, func(t *testing.T) { if Add(c.a, c.b) != c.want { t.Error(\"sum\") } })\n}\n" + after + "}\n"
}

const redRows = `{"zero", 1, 0, 1}, {"ones", 1, 1, 2}, {"mixed", 2, 3, 5}`

// tableRound leaves TestAdd passing at the base with one row, so its new rows are judged on their own.
func tableRound(t *testing.T, after string) string {
	t.Helper()
	d := repo(t)
	put(t, d, "value.go", addDiff)
	put(t, d, "add_test.go", addTable(`{"zero", 1, 0, 1}`, ""))
	commitPending(t, d)
	put(t, d, "add_test.go", addTable(redRows, after))
	return d
}

func recordRound(t *testing.T, d string) string {
	t.Helper()
	commitPending(t, d)
	out, code := findings.Record(d, "go test -count=1 .", "HEAD^", wait)
	if code != 0 {
		t.Fatalf("record: %d %q", code, out)
	}
	return out
}

func reject(t *testing.T, d, id string) {
	t.Helper()
	if out, code := findings.SetVerdict(d, id, "rejected", "not promised"); code != 0 {
		t.Fatalf("verdict: %d %q", code, out)
	}
}

// listed is each item as "status test", without the gates' own items.
func listed(a findings.Answer) []string {
	var got []string
	for _, i := range a.Items {
		if i.Test != "" {
			got = append(got, i.Status+" "+i.Test)
		}
	}
	return got
}

func wantListed(t *testing.T, a findings.Answer, want ...string) {
	t.Helper()
	if got := listed(a); !reflect.DeepEqual(got, want) {
		t.Fatalf("items %q want %q: %+v", got, want, a)
	}
}

func TestAParentOfRedRowsIsNotAFinding(t *testing.T) {
	d := tableRound(t, "")
	out := recordRound(t, d)
	want := "F1 recorded add_test.go " + parent + "/mixed\nF2 recorded add_test.go " + parent + "/ones\n"
	if out != want {
		t.Fatalf("record: %q want %q", out, want)
	}
	reject(t, d, "F1")
	wantListed(t, next(t, d, 1), "rejected "+parent+"/mixed", "open "+parent+"/ones")
}

func TestAParentWithoutRedRowsIsStillAFinding(t *testing.T) {
	d := repo(t)
	put(t, d, "value.go", addSum)
	put(t, d, "add_test.go", addTable(`{"zero", 1, 0, 1}`, ""))
	commitPending(t, d)
	put(t, d, "add_test.go", addTable(redRows, "if Flag() != 1 { t.Error(\"flag\") }\n"))
	if out := recordRound(t, d); out != "F1 recorded add_test.go "+parent+"\n" {
		t.Fatalf("record: %q", out)
	}
}

func TestAParentFailingAfterItsRowsPassIsListed(t *testing.T) {
	d := tableRound(t, "if Flag() != 1 { t.Error(\"flag\") }\n")
	recordRound(t, d)
	wantListed(t, next(t, d, 1), "open "+parent+"/mixed", "open "+parent+"/ones")
	put(t, d, "value.go", addSum)
	a := next(t, d, 1)
	wantListed(t, a, "failing "+parent)
	if a.Next != "fix" {
		t.Fatalf("the loop converged on a failing parent: %+v", a)
	}
}

func TestARejectedParentCoversItsFailingRows(t *testing.T) {
	d := repo(t)
	put(t, d, "value.go", addDiff)
	commitPending(t, d)
	put(t, d, "add_test.go", addTable(redRows, ""))
	if out := recordRound(t, d); out != "F1 recorded add_test.go "+parent+"\n" {
		t.Fatalf("record: %q", out)
	}
	reject(t, d, "F1")
	wantListed(t, next(t, d, 1), "rejected "+parent)
}

func TestARegistryWithParentAndRowsStillConverges(t *testing.T) {
	d := tableRound(t, "")
	recordRound(t, d)
	data, err := os.ReadFile(registryFile(t))
	if err != nil {
		t.Fatal(err)
	}
	var stored map[string]any
	if err := json.Unmarshal(data, &stored); err != nil {
		t.Fatal(err)
	}
	list := stored["findings"].([]any)
	old := map[string]any{}
	for k, v := range list[0].(map[string]any) {
		old[k] = v
	}
	old["id"], old["test"] = "F9", parent
	stored["findings"], stored["next_id"] = append(list, old), 10
	if data, err = json.Marshal(stored); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(registryFile(t), data, 0o600); err != nil {
		t.Fatal(err)
	}
	wantListed(t, next(t, d, 1), "open "+parent+"/mixed", "open "+parent+"/ones", "open "+parent)
	put(t, d, "value.go", addSum)
	a := next(t, d, 1)
	wantListed(t, a)
	if a.Next != "tsp" || !strings.Contains(a.Review, "3 fixed, 0 open") {
		t.Fatalf("did not converge: %+v", a)
	}
}
