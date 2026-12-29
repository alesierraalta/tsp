package bench

import (
	"slices"
	"testing"
	"time"
)

// A changed Go test file with a suite method must not be hidden by a -run filter built only from
// top-level Test functions in the change (#972).
func TestRedCheckRunsGoSuiteMethodBesidePlainTest(t *testing.T) {
	const runner = `package m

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
	const method = `func (s *MySuite) TestNewBug() {
	if Value() != 1 {
		s.t.Fatal("bug")
	}
}
`
	const plain = `func TestPlain(t *testing.T) {
	if Value() < 0 {
		t.Fatal("unexpected")
	}
}
`
	for _, tc := range []struct {
		name  string
		files map[string]string
	}{
		{
			name: "same file holds plain test and suite method",
			files: map[string]string{
				"extra_test.go": "package m\n\nimport \"testing\"\n\n" + plain + "\n" + method,
			},
		},
		{
			name: "sibling changed files hold plain test and suite method",
			files: map[string]string{
				"plain_test.go":  "package m\n\nimport \"testing\"\n\n" + plain,
				"method_test.go": "package m\n\n" + method,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, dir, "go.mod", "module example.com/m\n\ngo 1.22\n")
			writeFile(t, dir, "value.go", "package m\n\nfunc Value() int { return 0 }\n")
			writeFile(t, dir, "suite_test.go", runner)
			runGitInTest(t, dir, "init", "-q")
			runGitInTest(t, dir, "add", "-A")
			runGitInTest(t, dir, "commit", "-qm", "base")

			writeFile(t, dir, "value.go", "package m\n\nfunc Value() int { return 1 }\n")
			for name, body := range tc.files {
				writeFile(t, dir, name, body)
			}

			rep, err := RedCheck(dir, "", time.Minute)
			if err != nil {
				t.Fatalf("RedCheck: %v", err)
			}
			wantRed := []string{"example.com/m.TestMySuite", "example.com/m.TestMySuite/TestNewBug"}
			if !slices.Equal(rep.Red, wantRed) || len(rep.Uncollected) != 0 {
				t.Fatalf("red = %v, pins = %v, uncollected = %+v; want red %v and no uncollected", rep.Red, rep.PinsNothing, rep.Uncollected, wantRed)
			}
		})
	}
}
