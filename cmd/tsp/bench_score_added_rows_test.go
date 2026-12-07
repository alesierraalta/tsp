package main

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/alesierraalta/tsp/internal/bench"
)

// commitPlanUnderGit writes the plan and commits it, so HEAD holds the plan the run started from.
func commitPlanUnderGit(t *testing.T, ws, doc string) {
	t.Helper()
	planPath := filepath.Join(ws, filepath.FromSlash(bench.PlanPath))
	if err := os.MkdirAll(filepath.Dir(planPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(planPath, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init"},
		{"config", "user.email", "test@example.com"},
		{"config", "user.name", "Test"},
		{"add", "--", bench.PlanPath},
		{"commit", "-m", "fixture"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", ws}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

// addedRowsPlan is a plan whose Findings table holds findings and whose ledger holds ledger, which is all the
// added-row reading needs to compare a run's document against the one it started from.
func addedRowsPlan(findings, ledger string) string {
	return "# Test plan\n\n## Findings\n\n" +
		"| Id | Finding (path:line, one line) | Severity | Data safe? | Evidence id | Status | Verdict | Reason | Pinning test |\n|---|---|---|---|---|---|---|---|---|\n" +
		findings + "\n## Evidence ledger\n\n" +
		"| Id | Claim | Executed | Inputs | Observed | Mutation | Reproduction | Label |\n|---|---|---|---|---|---|---|---|\n" + ledger
}

// captureStdout returns what fn wrote to os.Stdout, so a CLI function that prints its result does not flood the
// test log. The restore is deferred: a Fatalf inside fn leaves the process without fn's own cleanup.
func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	defer func() {
		os.Stdout = old
		_ = w.Close()
	}()
	fn()
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	out, _ := io.ReadAll(r)
	_ = r.Close()
	return string(out)
}

// replaceOnce swaps the first occurrence of old for new, which is all these fixtures need.
func replaceOnce(s, old, new string) string {
	for i := 0; i+len(old) <= len(s); i++ {
		if s[i:i+len(old)] == old {
			return s[:i] + new + s[i+len(old):]
		}
	}
	return s
}

// bench score --workspace is how a kept run is re-read by hand, so it has to credit the same rows the run's own
// scoring did. Before, it took ScoreWorkspaceWithAdjudication, which never read the added rows: a plan committed
// before the run scored found 1 recall 1 and never set detected at all.
func TestBenchScoreWorkspaceCreditsOnlyAddedRows(t *testing.T) {
	caseDir := setupMinimalBenchCase(t, "case-score-added")
	ws := t.TempDir()
	preExisting := "| F1 | src.txt:1 unused claim | M | yes | E1 | open | me | - | - |\n"
	added := "| F2 | src.txt:1 unused, added by the run | M | yes | E1 | open | me | - | - |\n"
	doc := addedRowsPlan(preExisting, "| E1 | c | cmd | i | o | m | r | observado |\n")
	commitPlanUnderGit(t, ws, doc)

	score := func() bench.Result {
		t.Helper()
		var code int
		out := captureStdout(t, func() {
			code = runBenchScore([]string{"--case", caseDir, "--workspace", ws})
		})
		if code != 0 {
			t.Fatalf("bench score --workspace exit = %d, want 0", code)
		}
		var got bench.Result
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("bench score wrote no result: %v\n%s", err, out)
		}
		return got
	}

	if got := score(); got.Detected != 0 || got.Found != 0 || got.Recall != 0 {
		t.Fatalf("unchanged plan = detected %d found %d recall %v, want no credit for the plan's own row", got.Detected, got.Found, got.Recall)
	}
	planPath := filepath.Join(ws, filepath.FromSlash(bench.PlanPath))
	if err := os.WriteFile(planPath, []byte(replaceOnce(doc, preExisting, preExisting+added)), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := score(); got.Detected != 1 || got.Found != 1 {
		t.Fatalf("added row = detected %d found %d, want 1 and 1", got.Detected, got.Found)
	}
}

// tsp bench rescore is the other entry point into a finished workspace's plan, and it reads the workspace through
// the same function: a plan the fixture committed at HEAD credits nothing, and the row the run wrote is the run's.
func TestBenchRescoreCreditsOnlyAddedRows(t *testing.T) {
	const name = "case-rescore-added"
	benchDir := t.TempDir()
	// rescore finds the case under <bench-dir>/cases/<name>, so the case is built there rather than beside it.
	for file, content := range map[string]string{
		"cases/" + name + "/KEY.json":             `{"id":"` + name + `","language":"node","suite":"sh run-tests.sh","defects":[{"id":"D1","file":"src.txt","line":1,"keywords":["unused"]}]}`,
		"cases/" + name + "/fixture/src.txt":      "hello\n",
		"cases/" + name + "/fixture/run-tests.sh": "exit 0\n",
	} {
		full := filepath.Join(benchDir, filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	results := t.TempDir()
	ws := filepath.Join(results, name, "1", "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	for file, content := range map[string]string{"src.txt": "hello\n"} {
		if err := os.WriteFile(filepath.Join(ws, file), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(ws, "run-tests.sh"), []byte("exit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	preExisting := "| F1 | src.txt:1 unused claim | M | yes | E1 | open | me | - | - |\n"
	added := "| F2 | src.txt:1 unused, added by the run | M | yes | E1 | open | me | - | - |\n"
	doc := addedRowsPlan(preExisting, "| E1 | c | cmd | i | o | m | r | observado |\n")
	commitPlanUnderGit(t, ws, doc)
	aggregate, err := json.Marshal(bench.Aggregate{TS: "t0", Model: "m", Runs: 1, Cases: []bench.Result{{Case: name, Run: 1, Total: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(results, "aggregate.json"), aggregate, 0o644); err != nil {
		t.Fatal(err)
	}

	rescore := func() bench.Result {
		t.Helper()
		var code int
		captureStdout(t, func() {
			code = runBenchRescore([]string{"--bench-dir", benchDir, results})
		})
		if code != 0 {
			t.Fatalf("bench rescore exit = %d, want 0", code)
		}
		raw, err := os.ReadFile(filepath.Join(results, "rescored", "aggregate.json"))
		if err != nil {
			t.Fatalf("bench rescore wrote no aggregate: %v", err)
		}
		var agg bench.Aggregate
		if err := json.Unmarshal(raw, &agg); err != nil {
			t.Fatalf("rescored aggregate: %v\n%s", err, raw)
		}
		if len(agg.Cases) != 1 {
			t.Fatalf("rescored aggregate holds %d cases, want the one run", len(agg.Cases))
		}
		return agg.Cases[0]
	}

	if got := rescore(); got.Detected != 0 || got.Found != 0 || got.Recall != 0 {
		t.Fatalf("rescored unchanged plan = detected %d found %d recall %v, want no credit for the plan's own row", got.Detected, got.Found, got.Recall)
	}
	planPath := filepath.Join(ws, filepath.FromSlash(bench.PlanPath))
	if err := os.WriteFile(planPath, []byte(replaceOnce(doc, preExisting, preExisting+added)), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := rescore(); got.Detected != 1 || got.Found != 1 {
		t.Fatalf("rescored added row = detected %d found %d, want 1 and 1", got.Detected, got.Found)
	}
}
