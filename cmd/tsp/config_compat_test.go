package main

import (
	"strings"
	"testing"
)

// S2 (#669): .tsp.json is one contract. The CLI reference documents "recording" for tsp replay and
// "environments" for tsp matrix, and both commands read them, so every command that reads the same
// declaration must accept them: a repository that declares what the reference documents keeps its
// ordinary verdict instead of being refused as an unknown field.
func TestCheckAcceptsTheDocumentedRecordingAndEnvironmentsKeys(t *testing.T) {
	dir := pathsRepo(t, "a.go")
	writeIn(t, dir, ".tsp.json", `{"recording":"recording.jsonl","environments":{"newest":"path:/usr/local/bin"}}`)
	writeIn(t, dir, "a.go", "package sample\n\nfunc F() int { return 1 }\n")

	code, out, errOut := runCheckCapturing(t, "--cwd", dir, "--paths", "a.go")
	if strings.Contains(out, "unknown field") {
		t.Fatalf("the documented keys must not be refused as unknown: stdout=%q stderr=%q", out, errOut)
	}
	if code != 1 || !strings.Contains(out, "no test was added or changed with it") {
		t.Fatalf("a declaration with the documented keys keeps the ordinary verdict: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

// The documented keys do not soften the contract: a key nobody documents is still a typo, and the
// check still fails closed rather than reading it as "nothing declared".
func TestCheckStillRefusesAnUndocumentedKeyBesideTheDocumentedOnes(t *testing.T) {
	dir := pathsRepo(t, "a.go")
	writeIn(t, dir, ".tsp.json", `{"recording":"recording.jsonl","enviroments":{"newest":"path:/usr/local/bin"}}`)

	code, out, errOut := runCheckCapturing(t, "--cwd", dir, "--paths", "a.go")
	if code != 2 || !strings.Contains(out, "unknown field") || !strings.Contains(out, "enviroments") {
		t.Fatalf("an undocumented key must fail closed: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

// The documented keys are declared once like every other key: two answers to one question have none.
func TestCheckRefusesADocumentedKeyDeclaredTwice(t *testing.T) {
	dir := pathsRepo(t, "a.go")
	writeIn(t, dir, ".tsp.json", `{"recording":"first.jsonl","recording":"second.jsonl"}`)

	code, out, errOut := runCheckCapturing(t, "--cwd", dir, "--paths", "a.go")
	if code != 2 || !strings.Contains(out, "recording") || !strings.Contains(out, "twice") {
		t.Fatalf("a repeated key must fail closed: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}

// Accepting the documented keys never weakens the values the shared reader already validates: a
// declaration that also carries an unusable gate is still refused.
func TestCheckStillRefusesAnUnusableGateBesideTheDocumentedKeys(t *testing.T) {
	dir := pathsRepo(t, "a.go")
	writeIn(t, dir, ".tsp.json", `{"recording":"recording.jsonl","gate":"sometimes"}`)

	code, out, errOut := runCheckCapturing(t, "--cwd", dir, "--paths", "a.go")
	if code != 2 || !strings.Contains(out, "gate") {
		t.Fatalf("an unusable gate must fail closed: code=%d stdout=%q stderr=%q", code, out, errOut)
	}
}
