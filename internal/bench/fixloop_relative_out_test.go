package bench

import (
	"testing"
	"time"
)

func TestFixLoopRunsWithARelativeOut(t *testing.T) {
	dir, tsp := sessionCase(t), tspBinary(t)
	key, err := LoadKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	agent := &fixLoopAgent{round1: witnessTest, base: agentPrompt(key, Options{})}
	benchDir := t.TempDir()
	t.Chdir(t.TempDir())
	agg, code := Run(Options{CasesGlob: dir, Runs: 1, Model: "m", FixLoop: true, TspPath: tsp,
		Timeout: 2 * time.Minute, SuiteTimeout: 2 * time.Minute, Out: "results", BenchDir: benchDir, Agent: agent.run})
	if code != 0 || len(agg.Cases) != 1 || agg.Cases[0].FixLoop == nil {
		t.Fatalf("code %d cases %+v", code, agg.Cases)
	}
	if loop := agg.Cases[0].FixLoop; !loop.Valid {
		t.Fatalf("the fix loop did not run: %s", loop.Reason)
	}
}
