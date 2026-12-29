package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/ci"
)

// fakeAttempts puts a gh on PATH where run 1 has five attempts of 300 s, the third cancelled and the fourth still
// going, run 2 has four of 200 s, run 4 one of 300 s, and the branch "slow" holds runs 1 and 4. History is empty
// unless NO_HISTORY makes it fail.
func fakeAttempts(t *testing.T) (env []string, calls string) {
	t.Helper()
	dir := t.TempDir()
	calls = filepath.Join(dir, "calls")
	script := `#!/bin/sh
echo "$*" >> ` + calls + `
for last; do :; done
r=${last#*/actions/}
head() { echo '{"id":'$1',"run_attempt":'$2',"created_at":"2026-01-0'$1'T10:00:00Z","status":"'${3:-completed}'","conclusion":"'${4:-success}'"}'; }
case "$r" in
  workflows\?*) echo '{"workflows":[{"path":".github/workflows/ci.yml","state":"active"}]}' ;;
  workflows/ci.yml/runs\?branch=feat%2Fslow*) echo "{\"workflow_runs\":[$(head 1 5),$(head 4 1)]}" ;;
  workflows/ci.yml/runs\?branch=*) echo '{"workflow_runs":[]}' ;;
  workflows/ci.yml/runs\?created=*) [ -z "$NO_HISTORY" ] || { echo "HTTP 500: broken" >&2; exit 1; }; echo '{"workflow_runs":[]}' ;;
  runs/1) head 1 5 ;;
  runs/2) head 2 4 ;;
  runs/1/attempts/3) head 1 3 completed cancelled ;;
  runs/1/attempts/4) head 1 4 in_progress '' ;;
  runs/[124]/attempts/[1-5]) head 1 1 ;;
  runs/2/attempts/*/jobs*) echo '{"jobs":[{"name":"unit","conclusion":"success","started_at":"2026-01-01T10:00:00Z","completed_at":"2026-01-01T10:03:20Z"}]}' ;;
  runs/[14]/attempts/*/jobs*) echo '{"jobs":[{"name":"unit","conclusion":"success","started_at":"2026-01-01T10:00:00Z","completed_at":"2026-01-01T10:05:00Z"}]}' ;;
  *) echo "HTTP 404: Not Found" >&2; exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return []string{"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH")}, calls
}

func TestCICompareReadsEveryAttemptOfRunsAndBranches(t *testing.T) {
	bin := buildCLI(t)
	env, calls := fakeAttempts(t)
	out, code := runCLIEnv(t, bin, env, "ci", "compare", "--json", "--before", "feat/slow, 1", "--after", "2")
	var c ci.Comparison
	if err := json.Unmarshal([]byte(out), &c); err != nil || code != 0 {
		t.Fatalf("exit %d: %v\n%s", code, err, out)
	}
	if c.Workflow != "ci.yml" || c.Verdict != ci.Faster || c.Before.Median != 300 || c.After.Median != 200 {
		t.Fatalf("answer: %+v", c)
	}
	// Run 1 is named by the branch and by its number, and counts once.
	if len(c.Before.Runs) != 4 || len(c.After.Runs) != 4 {
		t.Fatalf("runs: %+v %+v", c.Before.Runs, c.After.Runs)
	}
	want := []ci.Untimed{{Run: 1, Attempt: 3, Why: "ended in cancelled"}, {Run: 1, Attempt: 4, Why: "has not ended"}}
	if len(c.Before.LeftOut) != 2 || c.Before.LeftOut[0] != want[0] || c.Before.LeftOut[1] != want[1] {
		t.Fatalf("left out: %+v", c.Before.LeftOut)
	}
	log, _ := os.ReadFile(calls)
	for call := range strings.SplitSeq(strings.TrimSpace(string(log)), "\n") {
		if !strings.HasPrefix(call, "api --method GET repos/") {
			t.Fatalf("a call that is not a read: %q", call)
		}
	}
}

func TestCICompareExitsApartWhenItCannotTell(t *testing.T) {
	bin := buildCLI(t)
	env, _ := fakeAttempts(t)
	out, code := runCLIEnv(t, bin, append(env, "NO_HISTORY=1"), "ci", "compare", "--before", "1", "--after", "2")
	if code != 1 || !strings.Contains(out, "cannot tell: too few runs: 3 before and 4 after") || !strings.Contains(out, "note: the history could not be read") {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestCICompareRefusesWhatItCannotRead(t *testing.T) {
	bin := buildCLI(t)
	env, _ := fakeAttempts(t)
	for _, c := range []struct {
		name, want string
		args       []string
	}{
		{"one side only", "--before and --after name the runs", []string{"--before", "1"}},
		{"a run on both sides", "run 1 is on both sides", []string{"--before", "feat/slow", "--after", "2,1"}},
		{"a branch without runs", "gone has no run of ci.yml", []string{"--before", "gone", "--after", "2"}},
		{"a run that is not there", "HTTP 404: Not Found", []string{"--before", "77", "--after", "2"}},
		{"a word it does not know", `unexpected argument "now"`, []string{"--before", "1", "--after", "2", "now"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if out, code := runCLIEnv(t, bin, env, append([]string{"ci", "compare"}, c.args...)...); code != 2 || !strings.Contains(out, c.want) {
				t.Fatalf("exit %d, want 2 and %q: %s", code, c.want, out)
			}
		})
	}
}

func TestCICompareExitsOneWhenBiasedBaselineReturnsToNormal(t *testing.T) {
	bin := buildCLI(t)
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	// 20 history runs at 185 s, interleaved ci-old (245 s, starting earlier) and ci-new (190 s).
	script := `#!/bin/sh
echo "$*" >> ` + calls + `
for last; do :; done
r=${last#*/actions/}
case "$r" in
  workflows\?*) echo '{"workflows":[{"path":".github/workflows/ci.yml","state":"active"}]}' ;;
  workflows/ci.yml/runs\?branch=ci-old*)
    echo '{"workflow_runs":['
    for i in 101 103 105 107 109; do
      [ "$i" != 101 ] && echo ','
      printf '{"id":%d,"run_attempt":1,"created_at":"2026-01-21T10:%02d:00Z","status":"completed","conclusion":"success"}' "$i" "$((i-100))"
    done
    echo ']}' ;;
  workflows/ci.yml/runs\?branch=ci-new*)
    echo '{"workflow_runs":['
    for i in 102 104 106 108 110; do
      [ "$i" != 102 ] && echo ','
      printf '{"id":%d,"run_attempt":1,"created_at":"2026-01-21T10:%02d:00Z","status":"completed","conclusion":"success"}' "$i" "$((i-100))"
    done
    echo ']}' ;;
  workflows/ci.yml/runs\?created=*)
    # Include run 101 (ci-old) if created filter uses after.first (10:02) instead of before.first (10:01).
    echo '{"workflow_runs":['
    case "$r" in
      *10%3A02*) printf '{"id":101,"run_attempt":1,"created_at":"2026-01-21T10:01:00Z","status":"completed","conclusion":"success"},' ;;
    esac
    for i in $(seq 1 20); do
      [ "$i" != 1 ] && echo ','
      printf '{"id":%d,"run_attempt":1,"created_at":"2026-01-%02dT10:00:00Z","status":"completed","conclusion":"success"}' "$i" "$i"
    done
    echo ']}' ;;
  runs/10[13579]/attempts/1/jobs*)
    echo '{"jobs":[{"name":"test","conclusion":"success","started_at":"2026-01-21T10:00:00Z","completed_at":"2026-01-21T10:04:05Z"}]}' ;;
  runs/10[2468]/attempts/1/jobs*|runs/110/attempts/1/jobs*)
    echo '{"jobs":[{"name":"test","conclusion":"success","started_at":"2026-01-21T10:00:00Z","completed_at":"2026-01-21T10:03:10Z"}]}' ;;
  runs/*/attempts/1/jobs*)
    echo '{"jobs":[{"name":"test","conclusion":"success","started_at":"2026-01-01T10:00:00Z","completed_at":"2026-01-01T10:03:05Z"}]}' ;;
  runs/*/attempts/1)
    echo '{"id":1,"run_attempt":1,"created_at":"2026-01-21T10:00:00Z","status":"completed","conclusion":"success"}' ;;
  *) echo "HTTP 404: $r" >&2; exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH")}
	out, code := runCLIEnv(t, bin, env, "ci", "compare", "--json", "--before", "ci-old", "--after", "ci-new")
	if code != 1 {
		t.Fatalf("exit %d, want 1\n%s", code, out)
	}
	var c ci.Comparison
	if err := json.Unmarshal([]byte(out), &c); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	if c.Verdict != ci.CannotTell || !strings.Contains(c.Why, "do not beat normal history") {
		t.Fatalf("got %s: %s", c.Verdict, c.Why)
	}
	// History cutoff must be before ci-old (10:01), not ci-new (10:02), so ci-old run 101 never leaks into history.
	log, _ := os.ReadFile(calls)
	if strings.Contains(string(log), "10%3A02") {
		t.Fatalf("history cutoff used after.first instead of earlier before.first:\n%s", log)
	}
}

func TestCICompareSkipsRedundantAttemptReadsAndBoundsHistory(t *testing.T) {
	bin := buildCLI(t)
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	// 4 before + 4 after (plus 1 failed single-attempt run on after) and 40 history runs.
	script := `#!/bin/sh
echo "$*" >> ` + calls + `
for last; do :; done
r=${last#*/actions/}
case "$r" in
  workflows\?*) echo '{"workflows":[{"path":".github/workflows/ci.yml","state":"active"}]}' ;;
  workflows/ci.yml/runs\?branch=ci-old*)
    echo '{"workflow_runs":['
    for i in 201 202 203 204; do
      [ "$i" != 201 ] && echo ','
      printf '{"id":%d,"run_attempt":1,"created_at":"2026-02-20T10:0%d:00Z","status":"completed","conclusion":"success"}' "$i" "$((i-200))"
    done
    echo ']}' ;;
  workflows/ci.yml/runs\?branch=ci-new*)
    echo '{"workflow_runs":['
    for i in 211 212 213 214; do
      [ "$i" != 211 ] && echo ','
      printf '{"id":%d,"run_attempt":1,"created_at":"2026-02-20T11:0%d:00Z","status":"completed","conclusion":"success"}' "$i" "$((i-210))"
    done
    echo ',{"id":215,"run_attempt":1,"created_at":"2026-02-20T11:05:00Z","status":"completed","conclusion":"failure"}'
    echo ']}' ;;
  workflows/ci.yml/runs\?created=*)
    echo '{"workflow_runs":['
    for i in $(seq 1 40); do
      [ "$i" != 1 ] && echo ','
      printf '{"id":%d,"run_attempt":1,"created_at":"2026-01-01T10:00:00Z","status":"completed","conclusion":"success"}' "$i"
    done
    echo ']}' ;;
  runs/20[1-4]/attempts/1/jobs*)
    echo '{"jobs":[{"name":"test","conclusion":"success","started_at":"2026-02-20T10:00:00Z","completed_at":"2026-02-20T10:04:00Z"}]}' ;;
  runs/21[1-4]/attempts/1/jobs*)
    echo '{"jobs":[{"name":"test","conclusion":"success","started_at":"2026-02-20T11:00:00Z","completed_at":"2026-02-20T11:02:30Z"}]}' ;;
  runs/*/attempts/1/jobs*)
    echo '{"jobs":[{"name":"test","conclusion":"success","started_at":"2026-01-01T10:00:00Z","completed_at":"2026-01-01T10:03:50Z"}]}' ;;
  runs/215/attempts/1)
    echo '{"id":215,"run_attempt":1,"created_at":"2026-02-20T11:05:00Z","status":"completed","conclusion":"failure"}' ;;
  runs/*/attempts/1)
    echo '{"id":1,"run_attempt":1,"created_at":"2026-02-20T10:00:00Z","status":"completed","conclusion":"success"}' ;;
  *) echo "HTTP 404: $r" >&2; exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH")}
	out, code := runCLIEnv(t, bin, env, "ci", "compare", "--json", "--before", "ci-old", "--after", "ci-new")
	if code != 0 {
		t.Fatalf("exit %d, want 0\n%s", code, out)
	}
	var c ci.Comparison
	if err := json.Unmarshal([]byte(out), &c); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	if len(c.After.LeftOut) != 1 || c.After.LeftOut[0].Run != 215 || c.After.LeftOut[0].Why != "ended in failure" {
		t.Fatalf("left out: %+v", c.After.LeftOut)
	}
	logBytes, _ := os.ReadFile(calls)
	lines := strings.Split(strings.TrimSpace(string(logBytes)), "\n")
	var attemptHeads, histJobs int
	for _, l := range lines {
		if strings.HasSuffix(l, "/attempts/1") {
			attemptHeads++
		}
		if strings.Contains(l, "/runs/215/") {
			t.Fatalf("fetched failed single-attempt run 215 redundantly: %q", l)
		}
		if strings.Contains(l, "/jobs") && !strings.Contains(l, "/runs/20") && !strings.Contains(l, "/runs/21") {
			histJobs++
		}
	}
	if attemptHeads != 0 {
		t.Fatalf("made %d redundant /attempts/1 calls for single-attempt runs, want 0", attemptHeads)
	}
	if histJobs > 30 {
		t.Fatalf("fetched %d history job lists, want <= 30", histJobs)
	}
}
