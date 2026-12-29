package bench

import (
	"os/exec"
	"reflect"
	"testing"
	"time"
)

// A test and a describe of the same name in two files are unrelated: neither verdict speaks for the other (#864).
func TestRedCheckNodeSameNameInAnotherFileKeepsEveryResult(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	const head = "import { test, describe, it } from 'node:test';\nimport assert from 'node:assert';\nimport { v } from './lib.mjs';\n"
	for _, tc := range []struct {
		name, whole, part string
		red, pins         []string
	}{
		{name: "both pass", whole: "1", part: "1", pins: []string{"api", "api/get"}},
		{name: "the nested one fails on the base", whole: "1", part: "2", red: []string{"api/get"}, pins: []string{"api"}},
		{name: "the top one fails on the base", whole: "2", part: "1", red: []string{"api"}, pins: []string{"api/get"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := redCheckRepo(t)
			writeFile(t, dir, "lib.mjs", "export const v = 1;\n")
			commitAll(t, dir, "base")
			writeFile(t, dir, "lib.mjs", "export const v = 2;\n")
			writeFile(t, dir, "a.test.mjs", head+"test('api', () => assert.ok(v >= "+tc.whole+"));\n")
			writeFile(t, dir, "b.test.mjs", head+"describe('api', () => { it('get', () => assert.ok(v >= "+tc.part+")); });\n")
			rep, err := RedCheck(dir, "", time.Minute)
			if err != nil {
				t.Fatalf("RedCheck: %v", err)
			}
			if !reflect.DeepEqual(rep.Red, tc.red) || !reflect.DeepEqual(rep.PinsNothing, tc.pins) {
				t.Fatalf("red = %v, pins = %v; want red %v, pins %v", rep.Red, rep.PinsNothing, tc.red, tc.pins)
			}
		})
	}
}
