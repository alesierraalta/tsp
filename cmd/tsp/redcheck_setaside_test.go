package main

import (
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

// adaptedRepo commits package a with a test of F, then gives F a second result, adapts that test and changes G.
func adaptedRepo(t *testing.T, adapted, honest string) verdictRepo {
	t.Helper()
	r := newVerdictRepo(t, map[string]string{
		"go.mod":      "module m\n\ngo 1.21\n",
		"a/a.go":      "package a\n\nfunc F() int { return 1 }\n\nfunc G() int { return 1 }\n",
		"a/a_test.go": goCheck("a", "TestF", "F() != 1"),
	})
	r.write("a/a.go", "package a\n\nfunc F() (int, bool) { return 1, true }\n\nfunc G() int { return 2 }\n")
	r.write("a/a_test.go", adapted)
	r.write("a/honest_test.go", honest)
	return r
}

const adaptedTest = `package a

import "testing"

func TestF(t *testing.T) {
	if v, _ := F(); v != 1 {
		t.Fatal()
	}
}
`

func redcheckJSON(t *testing.T, dir string) (int, map[string]any, string) {
	t.Helper()
	code, stdout, stderr := runRedcheckCapturing(t, buildCLI(t), dir, "--json")
	return code, parseSingleJSONObject(t, stdout), stdout + stderr
}

func setAsideFiles(raw map[string]any) map[string]string {
	out := map[string]string{}
	entries, _ := raw["uncollected"].([]any)
	for _, e := range entries {
		m, _ := e.(map[string]any)
		file, _ := m["file"].(string)
		out[file], _ = m["reason"].(string)
	}
	return out
}

func TestRedcheckSetsAsideTheAdaptedTestAndJudgesTheRest(t *testing.T) {
	r := adaptedRepo(t, adaptedTest, goCheck("a", "TestG", "G() != 2"))
	code, raw, all := redcheckJSON(t, r.dir)
	if code != 0 || !reflect.DeepEqual(raw["red"], []any{"m/a.TestG"}) || !reflect.DeepEqual(raw["new_code"], []any{}) || !reflect.DeepEqual(raw["pins_nothing"], []any{}) {
		t.Fatalf("exit %d, want 0 with red [m/a.TestG] and no new code:\n%s", code, all)
	}
	aside := setAsideFiles(raw)
	if len(aside) != 1 || !strings.Contains(aside["a/a_test.go"], "set aside") || !strings.Contains(aside["a/a_test.go"], "assignment mismatch") {
		t.Fatalf("want a/a_test.go set aside with the compiler's line:\n%s", all)
	}
	code, stdout, stderr := runRedcheckCapturing(t, buildCLI(t), r.dir)
	if code != 0 || !strings.Contains(stdout, "could not collect: a/a_test.go (set aside") || !strings.Contains(stdout, "assignment mismatch") {
		t.Fatalf("exit %d, want the set-aside file named in the text:\n%s%s", code, stdout, stderr)
	}
}

func TestRedcheckTextSpeaksOnlyForTheJudgedTests(t *testing.T) {
	for _, tt := range []struct{ name, adapted, honest, want string }{
		{"red beside a set-aside file", adaptedTest, goCheck("a", "TestG", "G() != 2"), "every judged test fails on the unmodified code."},
		{"none red beside a set-aside file", adaptedTest, goCheck("a", "TestG", "G() < 1"), "no judged test fails on the unmodified code"},
		{"everything was judged", goCheck("a", "TestF", "G() != 2"), goCheck("a", "TestG", "G() != 2"), "every new test fails on the unmodified code."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := adaptedRepo(t, tt.adapted, tt.honest)
			_, stdout, stderr := runRedcheckCapturing(t, buildCLI(t), r.dir)
			if !strings.Contains(stdout, tt.want) {
				t.Fatalf("want %q:\n%s%s", tt.want, stdout, stderr)
			}
		})
	}
}

func TestRedcheckDoesNotLendAnotherPackagesCompilerLine(t *testing.T) {
	r := adaptedRepo(t, adaptedTest, goCheck("a", "TestG", "G() != 2"))
	r.write("a/other_test.go", goCheck("a", "TestOther", "G() != 2"))
	r.addPackage("x", "H", "TestH")
	_, stdout, stderr := runRedcheckCapturing(t, buildCLI(t), r.dir, "--json", "--suite", "go test ./a/ ./x/ -run '^(TestG|TestH)$'")
	raw := parseSingleJSONObject(t, stdout)
	if got := setAsideFiles(raw)["a/other_test.go"]; got != "the suite reported no outcome for its tests" {
		t.Fatalf("reason %q, want no line from package x:\n%s%s", got, stdout, stderr)
	}
}

func TestRedcheckKeepsNewCodeWhenTheRestNeedsTheFile(t *testing.T) {
	helper := adaptedTest + "\nfunc want() int { return 2 }\n"
	main := adaptedTest + "\nfunc TestMain(m *testing.M) { m.Run() }\n"
	setup := adaptedTest + "\nfunc init() {}\n"
	for name, files := range map[string][2]string{
		"helper":   {helper, goCheck("a", "TestG", "G() != want()")},
		"TestMain": {main, goCheck("a", "TestG", "G() != 2")},
		"init":     {setup, goCheck("a", "TestG", "G() != 2")},
	} {
		t.Run(name, func(t *testing.T) {
			r := adaptedRepo(t, files[0], files[1])
			code, raw, all := redcheckJSON(t, r.dir)
			if code != 1 || !reflect.DeepEqual(raw["red"], []any{}) || !reflect.DeepEqual(raw["new_code"], []any{"a"}) || len(setAsideFiles(raw)) != 0 {
				t.Fatalf("exit %d, want 1 with new_code [a] and nothing set aside:\n%s", code, all)
			}
		})
	}
}

func TestRedcheckDoesNotSetAsideATestBrokenOnTheNewCodeToo(t *testing.T) {
	r := adaptedRepo(t, goCheck("a", "TestF", "Missing() != 1"), goCheck("a", "TestG", "G() != 2"))
	_, stdout, stderr := runRedcheckCapturing(t, buildCLI(t), r.dir)
	if all := stdout + stderr; strings.Contains(all, "set aside") || strings.Contains(all, "fails on the unmodified code: m/a.TestG") {
		t.Fatalf("a file that does not build on the change must stay reported as broken:\n%s", all)
	}
}

func TestRedcheckBoundsTheRebuildsOfAPackage(t *testing.T) {
	// Each file needs a helper of the one before, so every rebuild names one more.
	link := func(n, needs string) string {
		return goCheck("a", "Test"+n, needs+"() != 0") + "\nfunc help" + n + "() int { return 0 }\n"
	}
	for _, tt := range []struct {
		name  string
		chain []string
		red   []any
	}{
		{"within the bound", []string{"B", "C"}, []any{"m/a.TestG"}},
		{"past the bound", []string{"B", "C", "D"}, []any{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := adaptedRepo(t, adaptedTest+"\nfunc helpA() int { return 0 }\n", goCheck("a", "TestG", "G() != 2"))
			needs := "helpA"
			for _, n := range tt.chain {
				r.write("a/"+strings.ToLower(n)+"_test.go", link(n, needs))
				needs = "help" + n
			}
			_, raw, all := redcheckJSON(t, r.dir)
			if !reflect.DeepEqual(raw["red"], tt.red) {
				t.Fatalf("want red %v:\n%s", tt.red, all)
			}
		})
	}
}

func TestFindingsRecordNamesTheTestsItDidNotJudge(t *testing.T) {
	for _, tt := range []struct{ name, adapted, suite, unjudged string }{
		{"set aside", adaptedTest, "", "a/a_test.go"},
		{"new code", adaptedTest + "\nfunc init() {}\n", "", "a (new code)"},
		{"left out by the suite", adaptedTest, "go test ./a/ -run '^TestG$'", "a/a_test.go, a/other_test.go"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := adaptedRepo(t, tt.adapted, goCheck("a", "TestG", "G() == 0"))
			args := []string{"findings", "record", "--cwd", r.dir, "--since", "HEAD~1"}
			if tt.suite != "" {
				r.write("a/other_test.go", goCheck("a", "TestOther", "G() != 2"))
				args = append(args, "--suite", tt.suite)
			}
			t.Setenv("TSP_HOME", t.TempDir())
			for _, args := range [][]string{{"add", "-A"}, {"commit", "-qm", "change"}} {
				if out, err := exec.Command("git", append([]string{"-C", r.dir}, args...)...).CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, out)
				}
			}
			out, _ := exec.Command(buildCLI(t), args...).CombinedOutput()
			last := string(out)[max(0, strings.Index(string(out), "no defect witnesses recorded")):]
			if !strings.HasPrefix(last, "no defect witnesses recorded") || strings.Contains(last, "no new or changed test fails") || !strings.Contains(last, "not judged as red or green: "+tt.unjudged) {
				t.Fatalf("record:\n%s", out)
			}
		})
	}
}
