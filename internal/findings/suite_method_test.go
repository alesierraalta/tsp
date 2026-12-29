package findings_test

import (
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/findings"
)

const suiteRunner = `package sample

import (
	"reflect"
	"strings"
	"testing"
)

type MySuite struct{ t *testing.T }

func TestMySuite(t *testing.T) {
	s := &MySuite{}
	v := reflect.ValueOf(s)
	for i := range v.NumMethod() {
		if name := v.Type().Method(i).Name; strings.HasPrefix(name, "Test") {
			t.Run(name, func(t *testing.T) {
				s.t = t
				v.Method(i).Call(nil)
			})
		}
	}
}
`

const suiteMethod = `
// Value is one.
func (s *MySuite) TestNewBug() {
	if Value() != 1 {
		s.t.Fatal("bug")
	}
}
`

// A suite method is the witness of its own failure, though the function that runs it did not change (#864).
func TestSuiteMethodWithUnchangedRunnerIsRecordedAndTracked(t *testing.T) {
	for _, tc := range []struct{ name, file, body string }{
		{name: "another file", file: "new_test.go", body: "package sample\n" + suiteMethod},
		{name: "the runner's file", file: "suite_test.go", body: suiteRunner + suiteMethod},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := repo(t)
			put(t, d, "suite_test.go", suiteRunner)
			commitPending(t, d)
			put(t, d, tc.file, tc.body)
			out, code := recordSuite(t, d, "")
			if code != 0 || !strings.Contains(out, "F1 recorded "+tc.file+" example.invalid/sample.TestMySuite/TestNewBug\n") || strings.Contains(out, "unjudged") {
				t.Fatalf("record = %d:\n%s", code, out)
			}
			if out, _ := findings.Check(d, wait); !strings.Contains(out, "F1 open") {
				t.Fatalf("check before the fix:\n%s", out)
			}
			put(t, d, "value.go", "package sample\nfunc Value() int { return 1 }\n")
			commitPending(t, d)
			if out, _ := findings.Check(d, wait); !strings.Contains(out, "F1 fixed") {
				t.Fatalf("check after the fix:\n%s", out)
			}
		})
	}
}
