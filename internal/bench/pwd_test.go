package bench

import (
	"path/filepath"
	"testing"
)

// An agent launched with an explicit environment inherits the bench's own PWD unless it is replaced: OpenCode
// walks up from PWD for skills, so a bench run started in the operator's home loaded the operator's skills even
// in the bare arm. Every agent environment names the workspace as PWD, exactly once.
func TestAgentEnvironmentsNameTheWorkspaceAsPWD(t *testing.T) {
	ws := t.TempDir()
	cfg := t.TempDir()
	base := []string{"HOME=/operator", "PWD=/operator/bench-lab", "PATH=/usr/bin"}
	for name, env := range map[string][]string{
		"pi":       inWorkspace(piEnv(base, cfg, "/tsp/bin"), ws),
		"opencode": inWorkspace(openCodeEnv(base, cfg, "/tsp/bin"), ws),
		"codex":    inWorkspace(codexEnv(base, cfg, "/tsp/bin"), ws),
		"claude":   inWorkspace(agentEnv(base, cfg, "/tsp/bin"), ws),
	} {
		want, _ := filepath.Abs(ws)
		if got := envValues(env, "PWD"); len(got) != 1 || got[0] != want {
			t.Fatalf("%s PWD = %q, want exactly [%q]", name, got, want)
		}
	}
	// An inherited environment (nil) stays nil: exec then sets PWD from Dir itself.
	if env := inWorkspace(nil, ws); env != nil {
		t.Fatalf("inherited environment = %v, want nil", env)
	}
}
