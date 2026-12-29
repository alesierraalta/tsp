package bench

import (
	"os/exec"
	"testing"
	"time"
)

// A file that registers its tests in a loop is named when the suite does not run it, exports or not (#864).
func TestRedCheckNamesALoopRegisteringFileTheSuiteLeavesOut(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	const imports = "import { test } from 'node:test';\n"
	const loop = "for (const n of ['a']) {\n  test(n, () => {});\n}\n"
	const export = "export const helper = 1;\n"
	for _, tc := range []struct {
		name, body, suite string
		named             bool
	}{
		{name: "loop with an export", body: imports + export + loop, suite: "node --test other.test.mjs", named: true},
		{name: "forEach with an export", body: imports + export + "['a'].forEach((n) => test(n, () => {}));\n", suite: "node --test other.test.mjs", named: true},
		{name: "loop alone", body: imports + loop, suite: "node --test other.test.mjs", named: true},
		{name: "exported test factory", body: imports + "export function define(n) {\n  test(n, () => {});\n}\n", suite: "node --test other.test.mjs"},
		{name: "loop the suite runs", body: imports + export + "for (const n of ['a']) {\n  test(n.toUpperCase(), () => {});\n}\n", suite: "node --test b.test.mjs"},
		{name: "loop a glob runs", body: imports + export + loop, suite: "node --test *.test.mjs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := redCheckRepo(t)
			writeFile(t, dir, "other.test.mjs", imports+"test('other', () => {});\n")
			commitAll(t, dir, "base")
			writeFile(t, dir, "b.test.mjs", tc.body)
			rep, err := RedCheck(dir, tc.suite, time.Minute)
			if err != nil {
				t.Fatalf("RedCheck: %v", err)
			}
			named := len(rep.Uncollected) == 1 && rep.Uncollected[0].File == "b.test.mjs" && rep.Uncollected[0].Reason == notCollectedReason
			if named != tc.named || !tc.named && len(rep.Uncollected) != 0 {
				t.Fatalf("uncollected = %+v, want named = %v", rep.Uncollected, tc.named)
			}
		})
	}
}
