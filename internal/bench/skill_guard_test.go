package bench

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeSkillGuardCase(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	caseDir := filepath.Join(dir, "cases", "case-1")
	if err := os.MkdirAll(filepath.Join(caseDir, "fixture"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(caseDir, "fixture", "go.mod"), []byte("module example.invalid/guard\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(caseDir, "fixture", "a.go"), []byte("package guard\nfunc F() int { return 1 }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(caseDir, "fixture", "a_test.go"), []byte("package guard\nimport \"testing\"\nfunc TestF(t *testing.T) { if F() != 1 { t.Fatal() } }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	key := `{"id":"case-1","family":"boundary","language":"go","suite":"go test ./...","defects":[{"id":"D1","description":"d1"}]}`
	if err := os.WriteFile(filepath.Join(caseDir, "key.json"), []byte(key), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestClaudeSkillGuard(t *testing.T) {
	caseDir := fakeCaseNamed(t, t.TempDir(), "case-1")

	files, err := embeddedSkillFiles(".")
	if err != nil {
		t.Fatal(err)
	}
	otherSkill := ""
	for p := range files {
		name := strings.Split(p, "/")[0]
		if name != "" && name != BenchSkill {
			otherSkill = name
			break
		}
	}
	if otherSkill == "" {
		t.Skip("no other embedded skill besides " + BenchSkill)
	}

	tests := []struct {
		name       string
		configMode string
		transcript string
		wantValid  bool
		wantNote   string
	}{
		{
			name:       "none arm with Skill(test-strategy) tool_use is invalid",
			configMode: ConfigNone,
			transcript: `{"type":"system","subtype":"init","skills":["deep-research","verify"]}` + "\n" +
				`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Skill","input":{"skill":"test-strategy"}}]}}` + "\n" +
				`{"type":"result","result":"done"}` + "\n",
			wantValid: false,
			wantNote:  "loaded skill not given to this arm: test-strategy",
		},
		{
			name:       "none arm with only built-ins in init and no Skill call stays valid",
			configMode: ConfigNone,
			transcript: `{"type":"system","subtype":"init","skills":["deep-research","design","verify","debug","code-review","simplify"]}` + "\n" +
				`{"type":"result","result":"done"}` + "\n",
			wantValid: true,
		},
		{
			name:       "bench arm calling Skill(test-strategy) stays valid",
			configMode: ConfigBench,
			transcript: `{"type":"system","subtype":"init","skills":["deep-research","test-strategy"]}` + "\n" +
				`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Skill","input":{"skill":"test-strategy"}}]}}` + "\n" +
				`{"type":"result","result":"done"}` + "\n",
			wantValid: true,
		},
		{
			name:       "bench arm calling another embedded tsp skill is invalid",
			configMode: ConfigBench,
			transcript: `{"type":"system","subtype":"init","skills":["deep-research","test-strategy"]}` + "\n" +
				`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Skill","input":{"skill":"` + otherSkill + `"}}]}}` + "\n" +
				`{"type":"result","result":"done"}` + "\n",
			wantValid: false,
			wantNote:  "loaded skill not given to this arm: " + otherSkill,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			outDir := filepath.Join(t.TempDir(), "out")
			var logBuf bytes.Buffer
			agg, _ := Run(Options{
				BenchDir:     t.TempDir(),
				CasesGlob:    caseDir,
				CaseCache:    t.TempDir(),
				Out:          outDir,
				Log:          &logBuf,
				Runner:       RunnerClaude,
				ConfigMode:   tc.configMode,
				Runs:         1,
				Timeout:      10 * time.Second,
				SuiteTimeout: 10 * time.Second,
				Agent: func(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
					return AgentResult{
						Result:     "done",
						Transcript: []byte(tc.transcript),
					}, nil
				},
			})
			if len(agg.Cases) != 1 {
				t.Fatalf("got %d cases, want 1 (log: %s)", len(agg.Cases), logBuf.String())
			}
			r := agg.Cases[0]
			if tc.wantValid {
				if r.Invalid {
					t.Fatalf("got Invalid=true (%q), want valid", r.InvalidReason)
				}
				return
			}
			if !r.Invalid {
				t.Fatalf("got Invalid=false, want invalid with %q", tc.wantNote)
			}
			if !strings.Contains(r.InvalidReason, tc.wantNote) {
				t.Fatalf("InvalidReason = %q, want %q", r.InvalidReason, tc.wantNote)
			}
		})
	}
}
