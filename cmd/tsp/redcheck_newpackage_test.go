package main

import (
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

const scopedToA = "go test ./a/ -run '^(TestF)$'"

// witnessRepo commits module m whose a.F returns 1, then changes it to 2 with a test that says so.
func witnessRepo(t *testing.T) verdictRepo {
	t.Helper()
	r := newVerdictRepo(t, map[string]string{
		"go.mod": "module m\n\ngo 1.21\n",
		"a/a.go": "package a\n\nfunc F() int { return 1 }\n",
		"b/b.go": "package b\n",
	})
	r.write("a/a.go", "package a\n\nfunc F() int { return 2 }\n")
	r.write("a/a_test.go", goCheck("a", "TestF", "F() != 2"))
	return r
}

func goCheck(pkg, name, fails string) string {
	return "package " + pkg + "\n\nimport \"testing\"\n\nfunc " + name + "(t *testing.T) {\n\tif " + fails + " {\n\t\tt.Fatal()\n\t}\n}\n"
}

func (r verdictRepo) addPackage(dir, fn, test string) {
	r.write(dir+"/"+dir+".go", "package "+dir+"\n\nfunc "+fn+"() int { return 1 }\n")
	r.write(dir+"/"+dir+"_test.go", goCheck(dir, test, fn+"() != 1"))
}

func TestRedcheckJudgesTheOtherPackagesBesideNewCode(t *testing.T) {
	newX := func(r verdictRepo) { r.addPackage("x", "G", "TestG") }
	nestedX := func(r verdictRepo) {
		newX(r)
		r.write("x/go.mod", "module x\n\ngo 1.21\n")
	}
	addedSymbol := func(r verdictRepo) {
		r.write("b/b.go", "package b\n\nfunc H() int { return 1 }\n")
		r.write("b/b_test.go", goCheck("b", "TestH", "H() != 1"))
	}
	brokenBoth := func(r verdictRepo) { r.write("c/c_test.go", goCheck("c", "TestC", "Missing() != 1")) }
	for _, tt := range []struct {
		name    string
		change  []func(verdictRepo)
		suite   string
		newCode []any
	}{
		{"new package", []func(verdictRepo){newX}, "", []any{"x"}},
		{"new module", []func(verdictRepo){nestedX}, "", []any{"x"}},
		{"suite limited to a", []func(verdictRepo){newX}, scopedToA, []any{"x"}},
		{"suite limited to a, new module", []func(verdictRepo){nestedX}, scopedToA, []any{"x"}},
		{"symbol added to an old package", []func(verdictRepo){addedSymbol}, "", []any{"b"}},
		{"broken package beside new code", []func(verdictRepo){addedSymbol, brokenBoth}, "go test ./...", []any{"b"}},
		{"suite leaves out a broken package", []func(verdictRepo){brokenBoth}, scopedToA, []any{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := witnessRepo(t)
			for _, change := range tt.change {
				change(r)
			}
			args := []string{"--json"}
			if tt.suite != "" {
				args = append(args, "--suite", tt.suite)
			}
			code, stdout, stderr := runRedcheckCapturing(t, buildCLI(t), r.dir, args...)
			raw := parseSingleJSONObject(t, stdout)
			if code != 0 || !reflect.DeepEqual(raw["red"], []any{"m/a.TestF"}) || !reflect.DeepEqual(raw["new_code"], tt.newCode) || !reflect.DeepEqual(raw["pins_nothing"], []any{}) {
				t.Fatalf("exit %d, want 0 with red [m/a.TestF] and new_code %v:\n%s%s", code, tt.newCode, stdout, stderr)
			}
		})
	}
}

func TestFindingsRecordKeepsTheWitnessBesideANewPackage(t *testing.T) {
	r := witnessRepo(t)
	r.addPackage("x", "G", "TestG")
	t.Setenv("TSP_HOME", t.TempDir())
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-qm", "change"}} {
		if out, err := exec.Command("git", append([]string{"-C", r.dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	out, err := exec.Command(buildCLI(t), "findings", "record", "--cwd", r.dir, "--since", "HEAD~1").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "m/a.TestF") {
		t.Fatalf("record: %v\n%s", err, out)
	}
}
