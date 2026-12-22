package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestFindingsCoverageCLIAndWaiver(t *testing.T) {
	t.Setenv("TSP_HOME", t.TempDir())
	t.Setenv("TSP_GENTLE_OBSERVATION", "")
	bin := buildCLI(t)
	dir := t.TempDir()

	git := func(cwd string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", cwd}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(cwd, rel, body string) {
		t.Helper()
		full := filepath.Join(cwd, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run := func(args ...string) (int, string, string) {
		t.Helper()
		cmd := exec.Command(bin, args...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode(), stdout.String(), stderr.String()
		}
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		return 0, stdout.String(), stderr.String()
	}
	decodeJSON := func(out string) map[string]any {
		t.Helper()
		dec := json.NewDecoder(strings.NewReader(out))
		var doc map[string]any
		if err := dec.Decode(&doc); err != nil {
			t.Fatalf("not valid JSON: %v\n%q", err, out)
		}
		var extra json.RawMessage
		if err := dec.Decode(&extra); err != io.EOF {
			t.Fatalf("trailing JSON output: %q", out)
		}
		return doc
	}

	git(dir, "init", "-q", "-b", "main")
	git(dir, "config", "user.email", "test@example.com")
	git(dir, "config", "user.name", "Test")
	write(dir, "go.mod", "module example.com/cli\n\ngo 1.22\n")
	write(dir, "a.go", "package cli\n\nfunc A() int { return 1 }\n")
	git(dir, "add", "-A")
	git(dir, "commit", "-qm", "base")
	git(dir, "switch", "-q", "-c", "feat")

	// 1. Help flags and usage errors.
	if code, _, errOut := run("findings", "coverage", "--help"); code != 0 || !strings.Contains(errOut, "Usage of findings coverage:") {
		t.Fatalf("coverage --help: exit=%d stderr=%q", code, errOut)
	}
	if code, out, errOut := run("findings", "coverage", "--cwd", dir, "extra"); code != 2 || out != "" || !strings.Contains(errOut, "tsp findings coverage") {
		t.Fatalf("coverage extra arg: exit=%d stdout=%q stderr=%q", code, out, errOut)
	}
	if code, _, _ := run("findings", "coverage", "--cwd", dir, "--no-such-flag"); code != 2 {
		t.Fatalf("coverage unknown flag: exit=%d want 2", code)
	}

	// 2. nothing_to_cover -> exit 3.
	code, out, errOut := run("findings", "coverage", "--cwd", dir, "--json")
	doc := decodeJSON(out)
	if code != 3 || errOut != "" || doc["state"] != "nothing_to_cover" || int(doc["exit"].(float64)) != 3 {
		t.Fatalf("nothing_to_cover: exit=%d stderr=%q doc=%v", code, errOut, doc)
	}
	if codeText, outText, _ := run("findings", "coverage", "--cwd", dir); codeText != 3 || !strings.Contains(outText, "nothing_to_cover") {
		t.Fatalf("nothing_to_cover text: exit=%d stdout=%q", codeText, outText)
	}

	// 3. not_covered -> exit 1.
	write(dir, "a.go", "package cli\n\nfunc A() int { return 2 }\n")
	git(dir, "add", "-A")
	git(dir, "commit", "-qm", "edit a")
	code, out, errOut = run("findings", "coverage", "--cwd", dir, "--json")
	doc = decodeJSON(out)
	if code != 1 || errOut != "" || doc["state"] != "not_covered" || int(doc["exit"].(float64)) != 1 {
		t.Fatalf("not_covered: exit=%d stderr=%q doc=%v", code, errOut, doc)
	}
	if _, ok := doc["uncommitted_files"].([]any); !ok {
		t.Fatalf("uncommitted_files must be a JSON array: %v", doc)
	}
	files := doc["uncovered_files"].([]any)
	gotFiles := []string{}
	for _, f := range files {
		gotFiles = append(gotFiles, f.(string))
	}
	if !slices.Equal(gotFiles, []string{"a.go"}) {
		t.Fatalf("uncovered_files: got %v want [a.go]", gotFiles)
	}
	if doc["gate"] != "ask" || doc["gate_reason"] == "" || !strings.Contains(doc["message"].(string), "tsp findings record") {
		t.Fatalf("missing gate/message fields: %v", doc)
	}

	// 4. Valid waiver created by `tsp check --base main --no-test-needed` is reported honestly.
	if wCode, wOut, wErr := run("check", "--cwd", dir, "--base", "main", "--no-test-needed", "refactor only"); wCode != 0 {
		t.Fatalf("record waiver failed: exit=%d stdout=%q stderr=%q", wCode, wOut, wErr)
	}
	code, out, errOut = run("findings", "coverage", "--cwd", dir, "--json")
	doc = decodeJSON(out)
	if code != 1 || errOut != "" || doc["waiver"] != true || doc["waiver_reason"] != "refactor only" {
		t.Fatalf("waived change: exit=%d stderr=%q doc=%v", code, errOut, doc)
	}
	if err := os.Remove(filepath.Join(dir, ".tsp-waiver.json")); err != nil {
		t.Fatal(err)
	}

	// 5. Record round -> covered -> exit 0.
	run("findings", "record", "--cwd", dir)
	code, out, errOut = run("findings", "coverage", "--cwd", dir, "--json")
	doc = decodeJSON(out)
	if code != 0 || errOut != "" || doc["state"] != "covered" || int(doc["exit"].(float64)) != 0 {
		t.Fatalf("covered: exit=%d stderr=%q doc=%v", code, errOut, doc)
	}

	// 6. unknown via bad --base -> exit 2.
	code, out, errOut = run("findings", "coverage", "--cwd", dir, "--base", "no-such-ref", "--json")
	doc = decodeJSON(out)
	if code != 2 || errOut != "" || doc["state"] != "unknown" || int(doc["exit"].(float64)) != 2 {
		t.Fatalf("unknown base: exit=%d stderr=%q doc=%v", code, errOut, doc)
	}
}
