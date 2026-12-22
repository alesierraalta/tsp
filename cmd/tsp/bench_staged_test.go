package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/bench"
)

// TestBenchStagedArmsRunWithTheirOwnConfigs drives the real CLI with a fake claude on PATH and
// verifies that each arm runs with the configuration --before-config and --after-config name: the
// arms' manifests record the two modes, the bench arm records its skill digest, and the agent is
// invoked the way a run with its own config directory is invoked. Without per-arm config
// directories both arms inherit the operator's configuration while the manifest claims otherwise.
func TestBenchStagedArmsRunWithTheirOwnConfigs(t *testing.T) {
	tspBin := buildTestTSPBinary(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	claudeDir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", claudeDir)
	caseDir := setupMinimalBenchCase(t, "case-staged-config")
	binDir := t.TempDir()
	argvLog := filepath.Join(t.TempDir(), "argv.log")
	script := "#!/bin/sh\n" +
		"echo \"$@\" >> " + argvLog + "\n" +
		"echo '{\"type\":\"result\",\"subtype\":\"success\",\"result\":\"nothing found\",\"total_cost_usd\":0.01,\"num_turns\":1,\"session_id\":\"fake\"}'\n"
	if err := os.WriteFile(filepath.Join(binDir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	out, benchDir := t.TempDir(), t.TempDir()
	args := []string{"bench", "staged", "--runner", "claude",
		"--cases", caseDir, "--out", out, "--bench-dir", benchDir,
		"--before-config", "none", "--after-config", "bench", "--runs", "1"}
	stdout, code := runCLI(t, tspBin, args...)
	if code != 0 {
		t.Fatalf("bench staged exit %d\n%s", code, stdout)
	}
	for arm, mode := range map[string]string{"before": "none", "after": "bench"} {
		data, err := os.ReadFile(filepath.Join(out, arm, "manifest.json"))
		if err != nil {
			t.Fatalf("read %s manifest: %v", arm, err)
		}
		var m bench.Manifest
		if err := json.Unmarshal(data, &m); err != nil {
			t.Fatalf("parse %s manifest: %v", arm, err)
		}
		if m.AgentConfig != mode {
			t.Fatalf("arm %s agent_config = %q, want %q", arm, m.AgentConfig, mode)
		}
	}
	// The bench arm runs with the throwaway config holding the skill under test: its manifest
	// records the skill content digest and the skill version. A run without a config directory
	// records neither.
	data, err := os.ReadFile(filepath.Join(out, "after", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var after bench.Manifest
	if err := json.Unmarshal(data, &after); err != nil {
		t.Fatal(err)
	}
	if after.SkillsDigest == "" {
		t.Fatal("the bench arm recorded no skills digest: it ran without its own config directory, so the recorded configuration is not what ran")
	}
	if after.SkillVersion == "unknown" || after.SkillVersion == "" {
		t.Fatalf("the bench arm recorded skill version %q: it ran without the skill file its config holds", after.SkillVersion)
	}
	// Both arms' runs must be valid, not failed: the fake claude's result line must be JSON.
	for _, arm := range []string{"before", "after"} {
		data, err := os.ReadFile(filepath.Join(out, arm, "case-staged-config", "1", "result.json"))
		if err != nil {
			t.Fatalf("read %s result: %v", arm, err)
		}
		var res bench.Result
		if err := json.Unmarshal(data, &res); err != nil {
			t.Fatalf("parse %s result: %v", arm, err)
		}
		if res.Failed || res.Invalid {
			t.Fatalf("%s arm run failed=%v invalid=%v (%s): the fake claude result line is not valid JSON", arm, res.Failed, res.Invalid, res.FailReason)
		}
	}
	// The agent was invoked with its own config directory for both arms: --setting-sources user,
	// and slash commands disabled on the bare arm only.
	argv, err := os.ReadFile(argvLog)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(argv)), "\n")
	if len(lines) != 2 {
		t.Fatalf("agent calls = %d, want 2 (one run per arm): %q", len(lines), lines)
	}
	noneCalls, benchCalls := 0, 0
	for _, line := range lines {
		if !strings.Contains(line, "--setting-sources user") {
			t.Fatalf("agent invoked without its own config directory (--setting-sources user missing): %q", line)
		}
		if strings.Contains(line, "--disable-slash-commands") {
			noneCalls++
		} else {
			benchCalls++
		}
	}
	if noneCalls != 1 || benchCalls != 1 {
		t.Fatalf("slash-command flag split = %d bare / %d bench, want 1/1: %q", noneCalls, benchCalls, lines)
	}
}

// TestBenchStagedArmConfigValidation refuses an arm configuration the runner cannot run, before
// anything is written and before any agent starts: the same restrictions bench run applies.
func TestBenchStagedArmConfigValidation(t *testing.T) {
	bin := buildCLI(t)
	cases := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{
			name:    "unknown runner",
			args:    []string{"bench", "staged", "--runner", "bogus", "--cases", filepath.Join(t.TempDir(), "none-*"), "--out", filepath.Join(t.TempDir(), "out")},
			wantErr: "unknown runner",
		},
		{
			name:    "codex runs only bare",
			args:    []string{"bench", "staged", "--runner", "codex", "--before-config", "bench", "--cases", filepath.Join(t.TempDir(), "none-*"), "--out", filepath.Join(t.TempDir(), "out")},
			wantErr: "runs only bare",
		},
		{
			name:    "product needs pi",
			args:    []string{"bench", "staged", "--runner", "claude", "--after-config", "product", "--cases", filepath.Join(t.TempDir(), "none-*"), "--out", filepath.Join(t.TempDir(), "out")},
			wantErr: "needs --runner pi",
		},
		{
			name:    "agy takes bench or none",
			args:    []string{"bench", "staged", "--runner", "agy", "--before-config", "some-dir", "--cases", filepath.Join(t.TempDir(), "none-*"), "--out", filepath.Join(t.TempDir(), "out")},
			wantErr: "takes",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, code := runCLI(t, bin, tc.args...)
			if code != 2 || !strings.Contains(out, tc.wantErr) {
				t.Fatalf("args %v: got exit %d output %q, want exit 2 containing %q", tc.args, code, out, tc.wantErr)
			}
		})
	}
}
