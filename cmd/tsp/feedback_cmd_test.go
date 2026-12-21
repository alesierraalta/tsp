package main

import (
	"strings"
	"testing"
)

func TestFeedbackFlagValidationCharacterization(t *testing.T) {
	bin := buildCLI(t)
	configDir := t.TempDir()

	cases := []struct {
		name     string
		args     []string
		wantCode int
		wantOut  string
	}{
		{
			name:     "empty file flag",
			args:     []string{"feedback", "--config-dir", configDir, "--file", ""},
			wantCode: 2,
			wantOut:  "feedback: --file requires a path",
		},
		{
			name:     "blank mark-reviewed token",
			args:     []string{"feedback", "--config-dir", configDir, "--mark-reviewed", "   "},
			wantCode: 2,
			wantOut:  "feedback: --mark-reviewed requires a non-empty token",
		},
		{
			name:     "pending combined with summary",
			args:     []string{"feedback", "--config-dir", configDir, "--pending", "--summary"},
			wantCode: 2,
			wantOut:  "feedback: --pending and --mark-reviewed cannot be combined with --template, --file, --plan, or --summary",
		},
		{
			name:     "mark-reviewed combined with plan",
			args:     []string{"feedback", "--config-dir", configDir, "--mark-reviewed", "tok", "--plan", "docs/PLAN.md"},
			wantCode: 2,
			wantOut:  "feedback: --pending and --mark-reviewed cannot be combined with --template, --file, --plan, or --summary",
		},
		{
			name:     "multiple non-review actions",
			args:     []string{"feedback", "--config-dir", configDir, "--template", "--summary"},
			wantCode: 2,
			wantOut:  "feedback: choose only one action",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, code := runCLI(t, bin, tc.args...)
			if code != tc.wantCode {
				t.Fatalf("exit = %d, want %d\n%s", code, tc.wantCode, out)
			}
			if !strings.Contains(out, tc.wantOut) {
				t.Fatalf("output = %q, want substring %q", out, tc.wantOut)
			}
		})
	}
}
