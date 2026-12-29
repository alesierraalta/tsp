package bench

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// A caller's --suite names the packages to run: a changed test elsewhere is named, never run (#971).
func TestRedCheckExplicitGoSuiteRunsOnlyNamedPackages(t *testing.T) {
	const head = "package a\n\nimport \"testing\"\n\n"
	witness := head + "func TestF(t *testing.T) {\n\tif F() != 1 {\n\t\tt.Fatal(F())\n\t}\n}\n"
	newSymbol := head + "func TestG(t *testing.T) {\n\tif G() != 1 {\n\t\tt.Fatal(G())\n\t}\n}\n"
	cases := []struct {
		name      string
		tests     map[string]string
		red, code []string
	}{
		{"a witness", map[string]string{"a/a_test.go": witness}, []string{"example.com/m/a.TestF"}, nil},
		{"new code", map[string]string{"a/g_test.go": newSymbol}, nil, []string{"a"}},
		{"a file set aside", map[string]string{"a/a_test.go": witness, "a/g_test.go": newSymbol}, []string{"example.com/m/a.TestF"}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir, ran := t.TempDir(), filepath.Join(t.TempDir(), "b-ran")
			write := func(files map[string]string) {
				for name, body := range files {
					path := filepath.Join(dir, name)
					if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
						t.Fatal(err)
					}
				}
			}
			write(map[string]string{
				"go.mod": "module example.com/m\n\ngo 1.22\n",
				"a/a.go": "package a\n\nfunc F() int { return 0 }\n",
				"b/b.go": "package b\n",
			})
			runGitInTest(t, dir, "init", "-q")
			runGitInTest(t, dir, "add", "-A")
			runGitInTest(t, dir, "commit", "-qm", "base")
			write(map[string]string{
				"a/a.go":      "package a\n\nfunc F() int { return 1 }\n\nfunc G() int { return F() }\n",
				"b/b_test.go": fmt.Sprintf("package b\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestB(t *testing.T) {\n\tos.WriteFile(%q, nil, 0o644)\n\tt.Fatal(\"b ran\")\n}\n", ran),
			})
			write(tc.tests)

			rep, err := RedCheck(dir, "go test ./a", 2*time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(ran); err == nil {
				t.Error("the suite ran ./b, which it does not name")
			}
			if !slices.Equal(rep.Red, tc.red) || !slices.Equal(rep.NewCode, tc.code) || len(rep.PinsNothing) != 0 {
				t.Errorf("red=%v new=%v pins=%v, want red=%v new=%v", rep.Red, rep.NewCode, rep.PinsNothing, tc.red, tc.code)
			}
			if !slices.ContainsFunc(rep.Uncollected, func(u Uncollected) bool { return u.File == "b/b_test.go" }) {
				t.Errorf("b/b_test.go is not named uncollected: %+v", rep.Uncollected)
			}
		})
	}
}
