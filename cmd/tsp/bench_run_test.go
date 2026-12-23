package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBenchRunFlags(t *testing.T) {
	bin := buildCLI(t)
	cases := []struct {
		name     string
		args     []string
		wantExit int
		wantErr  string
	}{
		{
			name:     "codex rejects bench agent-config",
			args:     []string{"bench", "run", "--runner", "codex", "--agent-config", "bench"},
			wantExit: 2,
			wantErr:  "bench run: --runner codex runs only bare; use --agent-config none or omit it\n",
		},
		{
			name:     "bench-all requires pi runner",
			args:     []string{"bench", "run", "--runner", "claude", "--agent-config", "bench-all"},
			wantExit: 2,
			wantErr:  "bench run: --agent-config bench-all needs --runner pi\n",
		},
		{
			name:     "product requires pi runner",
			args:     []string{"bench", "run", "--runner", "claude", "--agent-config", "product"},
			wantExit: 2,
			wantErr:  "bench run: --agent-config product needs --runner pi: the tsp extension is the Pi host adapter\n",
		},
		{
			name:     "agy rejects custom agent-config",
			args:     []string{"bench", "run", "--runner", "agy", "--agent-config", "custom"},
			wantExit: 2,
			wantErr:  "bench run: --runner agy takes --agent-config bench or none\n",
		},
		{
			name:     "sessions below 1 rejected",
			args:     []string{"bench", "run", "--sessions", "0"},
			wantExit: 2,
			wantErr:  "bench run: --sessions must be at least 1, got 0\n",
		},
		{
			name:     "sessions above 1 rejects rounds",
			args:     []string{"bench", "run", "--sessions", "2", "--rounds", "1"},
			wantExit: 2,
			wantErr:  "bench run: --sessions above 1 cannot be combined with --rounds or --escalate-model\n",
		},
		{
			name:     "sessions above 1 rejects escalate-model",
			args:     []string{"bench", "run", "--sessions", "2", "--escalate-model", "other"},
			wantExit: 2,
			wantErr:  "bench run: --sessions above 1 cannot be combined with --rounds or --escalate-model\n",
		},
		{
			name:     "empty-base requires as-change",
			args:     []string{"bench", "run", "--empty-base", "--cases", filepath.Join(t.TempDir(), "none-*"), "--out", filepath.Join(t.TempDir(), "out")},
			wantExit: 2,
			wantErr:  "bench run: --empty-base shapes the change --as-change presents, so it needs --as-change\n",
		},
		{
			name:     "gentle-review requires as-change",
			args:     []string{"bench", "run", "--runner", "gentle-review", "--cases", filepath.Join(t.TempDir(), "none-*"), "--out", filepath.Join(t.TempDir(), "out")},
			wantExit: 2,
			wantErr:  "bench run: --runner gentle-review reviews a change, so it needs --as-change\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, code := runCLI(t, bin, tc.args...)
			if code != tc.wantExit || !strings.Contains(out, tc.wantErr) {
				t.Fatalf("args %v: got exit %d output %q, want exit %d containing %q", tc.args, code, out, tc.wantExit, tc.wantErr)
			}
		})
	}
}

func TestBenchRunResumeFlagRefusals(t *testing.T) {
	bin := buildCLI(t)
	reading := t.TempDir()
	cases := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{
			name:    "resume with a different out",
			args:    []string{"bench", "run", "--resume", reading, "--out", t.TempDir()},
			wantErr: "bench run: --resume names the reading directory; --out must be empty or the same directory",
		},
		{
			name:    "resume with durations",
			args:    []string{"bench", "run", "--resume", reading, "--durations", reading},
			wantErr: "bench run: --durations cannot be combined with --resume",
		},
		{
			name:    "resume on a missing directory",
			args:    []string{"bench", "run", "--resume", filepath.Join(t.TempDir(), "missing")},
			wantErr: "bench run: --resume: no reading directory",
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

func TestBenchRunRejectsNonEmptyOut(t *testing.T) {
	bin := buildCLI(t)
	out := t.TempDir()
	if err := os.WriteFile(filepath.Join(out, "existing.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	output, code := runCLI(t, bin, "bench", "run", "--out", out, "--dry-run")
	if code != 2 {
		t.Fatalf("exit = %d, want 2; output = %q", code, output)
	}
	if !strings.Contains(output, "is not empty; refusing to overwrite or share an existing run") {
		t.Fatalf("output = %q, want non-empty refusal", output)
	}
}
