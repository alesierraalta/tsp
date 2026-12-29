package bench

import (
	"os/exec"
	"slices"
	"testing"
	"time"
)

// A Node test whose title is built by template interpolation or string concatenation is not a
// literal title, so redcheck must not claim it produced no outcome when it actually ran (#975).
func TestRedCheckNodeInterpolatedAndConcatenatedTitlesAreNotUncollected(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	const head = "import { test } from 'node:test';\nimport assert from 'node:assert/strict';\nimport { v } from './v.mjs';\nconst n = 1;\n"
	for _, tc := range []struct {
		name, body, suite string
		wantRed           []string
		wantUncollected   bool
	}{
		{
			name:    "interpolated template runs",
			body:    head + "test(`case ${n}`, () => { assert.equal(v, 2); });\n",
			suite:   "node --test a.test.mjs",
			wantRed: []string{"case 1"},
		},
		{
			name:    "concatenated string runs",
			body:    head + "test('case ' + n, () => { assert.equal(v, 2); });\n",
			suite:   "node --test a.test.mjs",
			wantRed: []string{"case 1"},
		},
		{
			name:    "plain template literal runs",
			body:    head + "test(`plain case`, () => { assert.equal(v, 2); });\n",
			suite:   "node --test a.test.mjs",
			wantRed: []string{"plain case"},
		},
		{
			name:            "interpolated template left out by suite is still uncollected",
			body:            head + "test(`case ${n}`, () => { assert.equal(v, 2); });\n",
			suite:           "node --test other.test.mjs",
			wantUncollected: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, dir, "v.mjs", "export const v = 1;\n")
			writeFile(t, dir, "other.test.mjs", "import { test } from 'node:test';\ntest('other', () => {});\n")
			runGitInTest(t, dir, "init", "-q")
			runGitInTest(t, dir, "add", "-A")
			runGitInTest(t, dir, "commit", "-qm", "base")

			writeFile(t, dir, "v.mjs", "export const v = 2;\n")
			writeFile(t, dir, "a.test.mjs", tc.body)

			rep, err := RedCheck(dir, tc.suite, time.Minute)
			if err != nil {
				t.Fatalf("RedCheck: %v", err)
			}
			if !slices.Equal(rep.Red, tc.wantRed) {
				t.Fatalf("red = %v, want %v (uncollected = %+v)", rep.Red, tc.wantRed, rep.Uncollected)
			}
			hasUncollected := slices.ContainsFunc(rep.Uncollected, func(u Uncollected) bool { return u.File == "a.test.mjs" })
			if hasUncollected != tc.wantUncollected {
				t.Fatalf("uncollected = %+v, want a.test.mjs present = %v", rep.Uncollected, tc.wantUncollected)
			}
		})
	}
}
