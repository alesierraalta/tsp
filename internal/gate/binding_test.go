package gate

import (
	"encoding/json"
	"testing"
)

func setBinding(t *testing.T, session, root, planPath string, run ...string) {
	t.Helper()
	raw := map[string]string{"session_id": session, "root": root, "planPath": planPath}
	if len(run) > 0 {
		raw["run"] = run[0]
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		t.Fatalf("encode binding: %v", err)
	}
	t.Setenv(BindingEnv, string(encoded))
}
