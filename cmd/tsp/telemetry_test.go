package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// telemetryRun runs the binary with TSP_HOME pointed at home and returns stdout, stderr and the exit code apart,
// because the contract is that telemetry never touches stdout.
func telemetryRun(t *testing.T, bin, home, stdin string, env []string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Env = append(os.Environ(), append([]string{"TSP_HOME=" + home, "TPP_HOME=", "RDD_PLUS_HOME=", "TSP_RUN_ID="}, env...)...)
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return stdout.String(), stderr.String(), 0
	case errors.As(err, &ee):
		return stdout.String(), stderr.String(), ee.ExitCode()
	}
	t.Fatalf("run %v: %v", args, err)
	return "", "", -1
}

func enableTelemetry(t *testing.T, bin, home string) {
	t.Helper()
	if out, errOut, code := telemetryRun(t, bin, home, "", nil, "feature", "enable", "telemetry"); code != 0 {
		t.Fatalf("enable telemetry = %d\n%s%s", code, out, errOut)
	}
}

func ledgerPath(home string) string { return filepath.Join(home, "telemetry", "events.jsonl") }

// readEvents decodes every ledger line, failing the test on a line that is not one JSON object.
func readEvents(t *testing.T, home string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(ledgerPath(home))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var events []map[string]any
	for _, line := range strings.Split(strings.TrimRight(string(data), "\n"), "\n") {
		var event map[string]any
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("ledger line is not one JSON object: %v\n%q", err, line)
		}
		events = append(events, event)
	}
	return events
}

func eventsOfKind(events []map[string]any, kind string) []map[string]any {
	var out []map[string]any
	for _, event := range events {
		if event["kind"] == kind {
			out = append(out, event)
		}
	}
	return out
}

func TestTelemetryOffWritesNothing(t *testing.T) {
	bin := buildCLI(t)
	home := t.TempDir()
	if _, _, code := telemetryRun(t, bin, home, "", nil, "version"); code != 0 {
		t.Fatalf("version exit = %d", code)
	}
	if _, err := os.Stat(filepath.Join(home, "telemetry")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("telemetry off created %s (err %v)", filepath.Join(home, "telemetry"), err)
	}
	valid := `{"source":"pi","host":{"turns":3}}`
	if out, errOut, code := telemetryRun(t, bin, home, valid, nil, "telemetry", "record"); code != 0 || out != "" {
		t.Fatalf("record with telemetry off = %d %q %q, want 0 and silence", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(home, "telemetry")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("record with telemetry off created the telemetry directory (err %v)", err)
	}
}

func TestTelemetryCommandEvent(t *testing.T) {
	bin := buildCLI(t)
	home := t.TempDir()
	plain, _, code := telemetryRun(t, bin, home, "", nil, "version")
	if code != 0 {
		t.Fatalf("version exit = %d", code)
	}
	enableTelemetry(t, bin, home)

	out, errOut, code := telemetryRun(t, bin, home, "", []string{"TSP_RUN_ID=run-42"}, "version")
	if code != 0 || out != plain || errOut != "" {
		t.Fatalf("version with telemetry on = %d %q %q, want %q unchanged and no stderr", code, out, errOut, plain)
	}
	_, _, planCode := telemetryRun(t, bin, home, "", nil, "plan", "check", "--path=secret-dir/plan.md", "--run", "secret-run")

	commands := eventsOfKind(readEvents(t, home), "command")
	if len(commands) != 2 {
		t.Fatalf("got %d command events, want 2 (version, plan check): %v", len(commands), commands)
	}
	version := commands[0]
	for key, want := range map[string]any{"schema": 1.0, "source": "tsp", "run_id": "run-42"} {
		if version[key] != want {
			t.Errorf("version event %s = %v, want %v", key, version[key], want)
		}
	}
	for _, key := range []string{"ts", "version", "commit", "skill", "os", "arch", "cpus", "machine"} {
		if _, ok := version[key]; !ok {
			t.Errorf("version event lacks %s: %v", key, version)
		}
	}
	command := version["command"].(map[string]any)
	if command["name"] != "version" || command["exit"] != 0.0 {
		t.Errorf("version command = %v", command)
	}
	if _, ok := command["duration_ms"]; !ok {
		t.Errorf("version command lacks duration_ms: %v", command)
	}

	plan := commands[1]
	if _, ok := plan["run_id"]; ok {
		t.Errorf("an unset TSP_RUN_ID must leave run_id absent, got %v", plan["run_id"])
	}
	pc := plan["command"].(map[string]any)
	if pc["name"] != "plan" || pc["sub"] != "check" || pc["exit"] != float64(planCode) {
		t.Errorf("plan command = %v, want plan/check exit %d", pc, planCode)
	}
	flags, _ := json.Marshal(pc["flags"])
	if string(flags) != `["path","run"]` {
		t.Errorf("plan flags = %s, want only the names [path run]", flags)
	}
	raw, _ := os.ReadFile(ledgerPath(home))
	for _, secret := range []string{"secret-dir", "secret-run", home} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("ledger carries an argument value %q:\n%s", secret, raw)
		}
	}
}

func TestTelemetryFailureLeavesTheCommandAlone(t *testing.T) {
	bin := buildCLI(t)
	home := t.TempDir()
	plain, _, _ := telemetryRun(t, bin, home, "", nil, "version")
	enableTelemetry(t, bin, home)
	if err := os.WriteFile(filepath.Join(home, "telemetry"), []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, errOut, code := telemetryRun(t, bin, home, "", nil, "version")
	if code != 0 || out != plain {
		t.Fatalf("version with a broken ledger = %d %q, want 0 %q", code, out, plain)
	}
	if lines := strings.Split(strings.TrimSpace(errOut), "\n"); len(lines) != 1 || !strings.HasPrefix(lines[0], "tsp telemetry:") {
		t.Fatalf("stderr = %q, want one line starting with \"tsp telemetry:\"", errOut)
	}
}

func TestTelemetryRecordHostEvent(t *testing.T) {
	bin := buildCLI(t)
	home := t.TempDir()
	enableTelemetry(t, bin, home)

	valid := `{"source":"pi","run_id":"run-7","session":"sess-abc","host":{"model":"anthropic/claude-haiku-5-5","turns":3,"tool_calls":5,"tool_errors":0,"wall_ms":1200,"tokens":{"input":10,"output":20,"cache_read":300,"cache_write":40},"per_turn":[{"input":10,"cache_read":300}],"tools":{"read":3,"bash":2},"offer":"accepted"}}`
	out, errOut, code := telemetryRun(t, bin, home, valid, nil, "telemetry", "record")
	if code != 0 || out != "" || errOut != "" {
		t.Fatalf("valid record = %d %q %q", code, out, errOut)
	}
	hosts := eventsOfKind(readEvents(t, home), "host_run")
	if len(hosts) != 1 {
		t.Fatalf("got %d host_run events, want 1", len(hosts))
	}
	event := hosts[0]
	if event["source"] != "pi" || event["run_id"] != "run-7" {
		t.Errorf("host envelope = %v", event)
	}
	if session, _ := event["session"].(string); !strings.HasPrefix(session, "session-") || strings.Contains(session, "sess-abc") {
		t.Errorf("session = %q, want a salted pseudonym", session)
	}
	host := event["host"].(map[string]any)
	if host["turns"] != 3.0 || host["tool_errors"] != 0.0 || host["offer"] != "accepted" {
		t.Errorf("host = %v", host)
	}
	if _, ok := host["compactions"]; ok {
		t.Errorf("an unmeasured count must stay absent, got compactions=%v", host["compactions"])
	}
	turn := host["per_turn"].([]any)[0].(map[string]any)
	if _, ok := turn["output"]; ok || turn["cache_read"] != 300.0 {
		t.Errorf("per_turn[0] = %v, want cache_read 300 and no output", turn)
	}

	for name, body := range map[string]string{
		"unknown key":       `{"source":"pi","host":{"turns":1,"prompt":"fix the bug"}}`,
		"free text model":   `{"source":"pi","host":{"model":"tell me a story"}}`,
		"negative count":    `{"source":"pi","host":{"turns":-1}}`,
		"unknown source":    `{"source":"cursor","host":{"turns":1}}`,
		"unknown offer":     `{"source":"pi","host":{"offer":"maybe"}}`,
		"tool name text":    `{"source":"pi","host":{"tools":{"rm -rf /":1}}}`,
		"two objects":       `{"source":"pi","host":{}} {"source":"pi","host":{}}`,
		"not json":          `turns=3`,
		"run id with space": `{"source":"pi","run_id":"a b","host":{}}`,
	} {
		out, errOut, code := telemetryRun(t, bin, home, body, nil, "telemetry", "record")
		if code != 2 || out != "" || !strings.HasPrefix(errOut, "tsp telemetry record:") {
			t.Errorf("%s: record = %d %q %q, want exit 2, no stdout, a tsp telemetry record: refusal", name, code, out, errOut)
		}
	}
	if got := len(eventsOfKind(readEvents(t, home), "host_run")); got != 1 {
		t.Errorf("refused records wrote host events: %d host_run events, want 1", got)
	}
	raw, _ := os.ReadFile(ledgerPath(home))
	if strings.Contains(string(raw), "fix the bug") || strings.Contains(string(raw), "story") {
		t.Errorf("refused content reached the ledger:\n%s", raw)
	}
}

func TestTelemetryConcurrentWritersKeepWholeLines(t *testing.T) {
	bin := buildCLI(t)
	home := t.TempDir()
	enableTelemetry(t, bin, home)
	const n = 16
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cmd := exec.Command(bin, "version")
			cmd.Env = append(os.Environ(), "TSP_HOME="+home, "TPP_HOME=", "RDD_PLUS_HOME=")
			_ = cmd.Run()
		}()
	}
	wg.Wait()
	if got := len(eventsOfKind(readEvents(t, home), "command")); got != n {
		t.Fatalf("got %d command events from %d concurrent runs", got, n)
	}
}
