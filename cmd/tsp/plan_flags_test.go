package main

import (
	"testing"
)

func TestPlanFlagGuards(t *testing.T) {
	bin := buildCLI(t)
	cases := []struct {
		name     string
		args     []string
		wantExit int
		wantOut  string
	}{
		{
			name:     "spec flag outside init exits 2",
			args:     []string{"plan", "gaps", "--spec", "req.md"},
			wantExit: 2,
			wantOut:  "plan: --spec is only valid with init\n",
		},
		{
			name:     "all flag outside gaps exits 2",
			args:     []string{"plan", "check", "--all"},
			wantExit: 2,
			wantOut:  "plan: --all is only valid with gaps\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, code := runCLI(t, bin, tc.args...)
			if code != tc.wantExit || out != tc.wantOut {
				t.Fatalf("args %v: got exit %d output %q, want exit %d output %q", tc.args, code, out, tc.wantExit, tc.wantOut)
			}
		})
	}
}
