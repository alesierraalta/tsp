package ci_test

import (
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/ci"
)

// jobLog builds a log as GitHub returns it: a time before every line, and a carriage return after it.
func jobLog(run int64, seconds float64, lines ...string) ci.JobLog {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString("2026-12-25T22:59:48.9233809Z " + l + "\r\n")
	}
	return ci.JobLog{Run: run, Job: "unit", Seconds: seconds, Text: b.String()}
}

func TestASlowTestIsNamedWhicheverRunnerPrintsIt(t *testing.T) {
	for _, c := range []struct {
		name, want string
		lines      []string
	}{
		{"node", "reaching the page cap (150 reads)", []string{"✔ quick (3.1ms)", "\x1b[32m✔ reaching the page cap (150 reads) (91904.83254ms)\x1b[39m"}},
		{"node, nested", "inner", []string{"▶ outer", "  ✔ inner (91904.8ms)"}},
		{"node writing TAP", "reaching the cap", []string{"# Subtest: reaching the cap", "ok 59 - reaching the cap", "  ---", "  duration_ms: 91904.8", "  ...", "not ok 60 - quick", "  duration_ms: 2.5"}},
		{"go", "TestCap", []string{"--- PASS: TestQuick (0.00s)", "--- PASS: TestCap (91.90s)"}},
		{"pytest", "tests/test_cap.py::test_cap", []string{"0.10s setup    tests/test_cap.py::test_cap", "91.90s call     tests/test_cap.py::test_cap"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := ci.ReadLogs([]ci.JobLog{jobLog(7, 230, c.lines...)})
			if !f.Timed || len(f.SlowTests) != 1 {
				t.Fatalf("findings: %+v", f)
			}
			if s := f.SlowTests[0]; s.Name != c.want || s.Run != 7 || s.Seconds < 91.8 || s.Seconds > 92 || s.Share < 0.39 || s.Share > 0.41 {
				t.Fatalf("slow test: %+v", s)
			}
		})
	}
}

func TestATestUnderAFifthOfTheJobOrTenSecondsIsNotSlow(t *testing.T) {
	long := ci.ReadLogs([]ci.JobLog{jobLog(1, 100, "--- PASS: TestA (19.00s)", "--- PASS: TestB (21.00s)", "--- PASS: TestC (30.00s)")})
	if len(long.SlowTests) != 2 || long.SlowTests[0].Name != "TestC" || long.SlowTests[1].Name != "TestB" {
		t.Fatalf("slowest first: %+v", long.SlowTests)
	}
	if short := ci.ReadLogs([]ci.JobLog{jobLog(1, 12, "--- PASS: TestA (9.00s)")}); len(short.SlowTests) != 0 || !short.Nothing() {
		t.Fatalf("a short job: %+v", short)
	}
}

func TestALogWithoutTimesIsNotCalledClean(t *testing.T) {
	r := ci.Report{Runs: 1, Logs: ci.ReadLogs([]ci.JobLog{jobLog(1, 300, "749 passed, 4 skipped in 139.41s")})}
	if r.Logs.Timed || r.Logs.Nothing() || !strings.Contains(ci.Text(r), "slow tests not judged") {
		t.Fatalf("%+v\n%s", r.Logs, ci.Text(r))
	}
}

const (
	miss     = "Cache not found for input keys: npm-1"
	goMiss   = "##[warning]Restore cache failed: Dependencies file is not found in /w. Supported file pattern: go.sum"
	restored = "Cache restored from key: debs-1"
	size     = "Cache Size: ~66 MB (69248917 B)"
)

func TestACacheThatSavesNothingIsNamed(t *testing.T) {
	for _, c := range []struct {
		name, kind string
		runs       int
		logs       [][]string
	}{
		{"it misses every time", ci.CacheNeverRestored, 3, [][]string{{miss}, {miss}, {miss}}},
		{"setup-go without go.sum", ci.CacheNeverRestored, 2, [][]string{{goMiss}, {goMiss}}},
		{"it missed once, as every cache does at first", "", 0, [][]string{{restored}, {restored}, {miss}}},
		{"one log is too little to say never", "", 0, [][]string{{miss}}},
		{"one of two caches works", "", 0, [][]string{{miss, restored}, {miss, restored}}},
		{"restored and downloaded again", ci.CacheDownloadedAnyway, 1, [][]string{{size, restored, "Fetched 69.3 MB in 1s (48.5 MB/s)"}, {miss}}},
		{"restored and only the lists downloaded", "", 0, [][]string{{size, restored, "Fetched 6,940 kB in 1s (8755 kB/s)"}}},
		{"downloaded before it was restored", "", 0, [][]string{{"Fetched 69.3 MB in 1s (48.5 MB/s)", size, restored}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var logs []ci.JobLog
			for i, lines := range c.logs {
				logs = append(logs, jobLog(int64(i), 60, lines...))
			}
			got := ci.ReadLogs(logs).Caches
			if c.kind == "" {
				if len(got) != 0 {
					t.Fatalf("caches: %+v", got)
				}
				return
			}
			if len(got) != 1 || got[0].Kind != c.kind || got[0].Runs != c.runs || got[0].Of != len(c.logs) {
				t.Fatalf("caches: %+v", got)
			}
		})
	}
}
