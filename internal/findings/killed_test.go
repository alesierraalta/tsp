//go:build linux

package findings_test

import (
	"strings"
	"testing"
	"time"

	"github.com/alesierraalta/tsp/internal/findings"
)

// The test binary's parent is the go command; the comm check keeps a reparented binary from killing anything else.
const killGo = `b, _ := os.ReadFile(fmt.Sprintf("/proc/%d/comm", os.Getppid()))
	if strings.TrimSpace(string(b)) != "go" {
		t.Fatal("parent is not go")
	}
	time.Sleep(time.Second)
	syscall.Kill(os.Getppid(), syscall.SIGKILL)
	time.Sleep(time.Second)`

const killSelf = `_, _, _, _ = fmt.Sprint, strings.TrimSpace, os.Getppid, time.Sleep
	syscall.Kill(os.Getpid(), syscall.SIGKILL)`

func recordedThenKilled(t *testing.T, kill string) string {
	t.Helper()
	d := repo(t)
	put(t, d, "value_test.go", redTest)
	commitPending(t, d)
	if out, code := findings.Record(d, "", "", wait); code != 0 {
		t.Fatalf("record: exit=%d %q", code, out)
	}
	put(t, d, "value.go", "package sample\nfunc Value() int { return 1 }\n")
	put(t, d, "zz_test.go", "package sample\nimport (\n\"fmt\"\n\"os\"\n\"strings\"\n\"syscall\"\n\"testing\"\n\"time\"\n)\nfunc TestKilled(t *testing.T) {\n\t"+kill+"\n}\n")
	commitPending(t, d)
	return d
}

func TestCheckAndNextNameAnEarlyEnd(t *testing.T) {
	for name, c := range map[string]struct{ kill, code string }{
		"go command killed":  {killGo, "-1"},
		"test binary killed": {killSelf, "1"},
	} {
		t.Run(name, func(t *testing.T) {
			d := recordedThenKilled(t, c.kill)
			want := "the run ended early (killed by a signal, exit code " + c.code + ") while running example.invalid/sample.TestKilled"
			out, code := findings.Check(d, wait)
			if code != 2 || !strings.Contains(out, "F1 unknown") || !strings.Contains(out, "(could not run: "+want+")") {
				t.Errorf("check: exit=%d %q", code, out)
			}
			a, _ := findings.Next(d, wait)
			if text := a.Text(); !strings.Contains(text, want) {
				t.Fatalf("next: %q", text)
			}
		})
	}
}

func TestOrdinaryRedSuiteAndTimeoutKeepTheirText(t *testing.T) {
	d := repo(t)
	put(t, d, "value_test.go", redTest)
	commitPending(t, d)
	if out, code := findings.Record(d, "", "", wait); code != 0 {
		t.Fatalf("record: exit=%d %q", code, out)
	}
	out, _ := findings.Check(d, wait)
	a, _ := findings.Next(d, wait)
	if both := out + a.Text(); strings.Contains(both, "ended early") || strings.Contains(both, "could not run") {
		t.Fatalf("an ordinary red suite is not an early end: %q", both)
	}
	out, _ = findings.Check(d, time.Millisecond)
	if !strings.Contains(out, "(could not run: timed out after 1ms)") || strings.Contains(out, "ended early") {
		t.Fatalf("timeout: %q", out)
	}
}
