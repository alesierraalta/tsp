package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/ci"
)

// fakeActions puts a gh on PATH that answers like GitHub: two workflows, 24 runs, and jobs that take 100 s until the
// fourteenth run and 200 s from it. The jobs of run 105 cannot be read. It logs every call.
func fakeActions(t *testing.T) (env []string, calls string) {
	t.Helper()
	dir := t.TempDir()
	calls = filepath.Join(dir, "calls")
	var list []string
	for i := range 24 {
		list = append(list, fmt.Sprintf(`{"id":%d,"run_attempt":2,"created_at":"2026-01-%02dT10:00:00Z","event":"push","head_branch":"main","head_sha":"%040d"}`, 100+i, i+1, i))
		end := "10:01:40"
		if i >= 13 {
			end = "10:03:20"
		}
		jobs := fmt.Sprintf(`{"jobs":[{"id":%[3]d,"name":"unit","conclusion":"success","started_at":"2026-01-%02[1]dT10:00:00Z","completed_at":"2026-01-%02[1]dT%[2]sZ","steps":[]},
{"name":"deploy","conclusion":"skipped","started_at":"2026-01-%02[1]dT23:00:00Z","completed_at":"2026-01-%02[1]dT23:00:00Z","steps":[]}]}`, i+1, end, 9000+i)
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprint(100+i)), []byte(jobs), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "runs"), []byte(`{"workflow_runs":[`+strings.Join(list, ",")+`]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
echo "$*" >> ` + calls + `
for last; do :; done
case "$last" in
  */actions/workflows\?*) echo '{"workflows":[{"path":".github/workflows/ci.yml","state":"active"},{"path":".github/workflows/old.yml","state":"disabled_manually"}'"$MORE"']}' ;;
  */workflows/ci.yml/runs*) cat ` + dir + `/runs ;;
  */jobs/90*/logs) [ -z "$NO_LOGS" ] || { echo "HTTP 410: Gone" >&2; exit 1; }
    printf '2026-01-01T10:00:00.1Z Cache not found for input keys: npm-%s\r\n2026-01-01T10:00:00.2Z \342\234\224 waits for the mail (90000.5ms)\r\n' "$last" ;;
  */runs/105/*) echo "HTTP 502: bad gateway" >&2; exit 1 ;;
  */attempts/2/jobs*) id=${last#*/runs/}; cat ` + dir + `/${id%%/*} ;;
  *) echo "HTTP 404: Not Found" >&2; exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return []string{"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH")}, calls
}

func TestCIReadsTheHistoryAndOnlyAsks(t *testing.T) {
	bin := buildCLI(t)
	env, calls := fakeActions(t)
	out, code := runCLIEnv(t, bin, env, "ci", "--json")
	var r ci.Report
	if err := json.Unmarshal([]byte(out), &r); err != nil || code != 0 {
		t.Fatalf("exit %d: %v\n%s", code, err, out)
	}
	if r.Workflow != "ci.yml" || r.Runs != 23 || len(r.UnreadRuns) != 1 || r.UnreadRuns[0] != 105 {
		t.Fatalf("what was read: %+v", r)
	}
	if len(r.Jumps) != 1 || r.Jumps[0].Run != 113 || r.Jumps[0].Before != 100 || r.Jumps[0].After != 200 {
		t.Fatalf("jumps: %+v", r.Jumps)
	}
	log, _ := os.ReadFile(calls)
	for _, call := range strings.Split(strings.TrimSpace(string(log)), "\n") {
		if !strings.HasPrefix(call, "api --method GET repos/") {
			t.Fatalf("a call that is not a read: %q", call)
		}
	}
	text, code := runCLIEnv(t, bin, env, "ci", "--workflow", "ci.yml")
	if code != 0 || !strings.Contains(text, "not read: 1 runs whose jobs GitHub did not return: 105") || !strings.Contains(text, "became slower on 2026-01-14") {
		t.Fatalf("exit %d: %s", code, text)
	}
}

func TestCIReadsTheLogsOfTheJobThatDecidesTheWait(t *testing.T) {
	bin := buildCLI(t)
	env, calls := fakeActions(t)
	out, code := runCLIEnv(t, bin, env, "ci")
	if code != 0 || !strings.Contains(out, `slow test: "waits for the mail" takes 1 min 30 s, 45% of "unit" (run 123)`) ||
		!strings.Contains(out, `useless cache: "unit" restored nothing in the last 3 runs: Cache not found for input keys: npm-`) {
		t.Fatalf("exit %d: %s", code, out)
	}
	log, _ := os.ReadFile(calls)
	if n := strings.Count(string(log), "/logs"); n != 3 || !strings.Contains(string(log), "jobs/9023/logs") {
		t.Fatalf("%d logs read, want the last 3:\n%s", n, log)
	}

	out, code = runCLIEnv(t, bin, append(env, "NO_LOGS=1"), "ci")
	if code != 0 || !strings.Contains(out, "logs not read, so slow tests and useless caches are not judged") || !strings.Contains(out, "HTTP 410: Gone") ||
		strings.Contains(out, "slow test:") || !strings.Contains(out, "became slower") {
		t.Fatalf("without logs, exit %d: %s", code, out)
	}
}

func TestCIRefusesWhatItCannotRead(t *testing.T) {
	bin := buildCLI(t)
	env, _ := fakeActions(t)
	for _, c := range []struct {
		name, want string
		env, args  []string
	}{
		{"two workflows and none named", "2 workflows; name one with --workflow: ci.yml, nightly.yml", []string{`MORE=,{"path":".github/workflows/nightly.yml","state":"active"}`}, nil},
		{"a workflow that is not there", "HTTP 404: Not Found", nil, []string{"--workflow", "nope.yml"}},
		{"no gh", "gh is not installed", []string{"PATH=" + t.TempDir()}, nil},
		{"a count of zero", "--runs is between 1 and 1000", nil, []string{"--runs", "0"}},
		{"a word it does not know", `unexpected argument "slow"`, nil, []string{"slow"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			out, code := runCLIEnv(t, bin, append(append([]string{}, env...), c.env...), append([]string{"ci"}, c.args...)...)
			if code != 2 || !strings.Contains(out, c.want) {
				t.Fatalf("exit %d, want 2 and %q: %s", code, c.want, out)
			}
		})
	}
}
