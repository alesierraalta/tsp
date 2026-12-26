package bench

import (
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The first run pins nothing, so it escalates, and a second round follows: three attempts, three records.
func TestEveryAttemptKeepsItsOwnLogAndTranscript(t *testing.T) {
	for _, bin := range []string{"go", "git"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s not on PATH", bin)
		}
	}
	calls := 0
	agent := func(_ context.Context, ws string, _ Key, _ Options) (AgentResult, error) {
		calls++
		writeFile(t, ws, "model/agent_test.go", blindTest)
		said := fmt.Sprintf("call %d\n", calls)
		return AgentResult{Raw: said, Transcript: []byte(said)}, nil
	}
	agg, _ := Run(Options{CasesGlob: escalateCase(t), Runs: 1, Model: "cheap", EscalateModel: "strong", Rounds: 2,
		Timeout: 2 * time.Minute, SuiteTimeout: 2 * time.Minute, Out: filepath.Join(t.TempDir(), "results"),
		BenchDir: t.TempDir(), Agent: agent})
	if len(agg.Cases) != 1 || calls != 3 {
		t.Fatalf("cases = %d, agent calls = %d, want 1 and 3", len(agg.Cases), calls)
	}
	dir := filepath.Dir(agg.Cases[0].Workspace)
	log, err := os.ReadFile(filepath.Join(dir, "agent.log"))
	if err != nil {
		t.Fatal(err)
	}
	for n := 1; n <= calls; n++ {
		if header := fmt.Sprintf("attempt %d exit_code", n); strings.Count(string(log), header) != 1 {
			t.Errorf("agent.log has %d headers %q, want 1", strings.Count(string(log), header), header)
		}
		f, err := os.Open(filepath.Join(dir, fmt.Sprintf("transcript-%d.jsonl.gz", n)))
		if err != nil {
			t.Errorf("attempt %d: %v", n, err)
			continue
		}
		defer f.Close()
		zr, err := gzip.NewReader(f)
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(zr)
		if want := fmt.Sprintf("call %d\n", n); err != nil || string(got) != want {
			t.Errorf("transcript-%d holds %q (%v), want %q", n, got, err, want)
		}
	}
}
