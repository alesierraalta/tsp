package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// verdictLoader reports as vitest 2 and jest do when a test file cannot be loaded: no assertion, and the cause in message.
const verdictLoader = `#!/usr/bin/env python3
import json, os, re, sys
jest = "jest" in sys.argv[1:]
results = []
for p in sys.argv[1:]:
    if not p.endswith(".js"):
        continue
    body = open(p).read()
    message = ""
    for spec in re.findall(r"from '([^']+)'", body):
        base = os.path.normpath(os.path.join(os.path.dirname(p), spec))
        found = spec.startswith(".") and any(os.path.isfile(base + e) for e in ("", ".js", ".ts", "/index.js"))
        if not found:
            if jest:
                message = "  ● Test suite failed to run\n\n    Cannot find module '%s' from '%s'\n\n      at Resolver (%s/node_modules/resolver.js:1:1)" % (spec, p, os.getcwd())
            else:
                message = "Failed to load url %s (resolved id: %s) in %s. Does the file exist?" % (spec, spec, os.path.abspath(p))
            break
    tests = [] if message else [{"fullName": n, "status": "failed"} for n in re.findall(r"test\('([^']+)'", body)]
    results.append({"name": os.path.abspath(p), "status": "failed", "message": message, "assertionResults": tests})
print(json.dumps({"testResults": results}))
`

const addedReason = ", which this change adds: there is no old behaviour to compare"

func importTest(spec string) string {
	return "import { x } from '" + spec + "'\ntest('uses " + spec + "', () => {})\n"
}

func loaderRepo(t *testing.T, runner string) verdictRepo {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "npx"), []byte(verdictLoader), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	r := newVerdictRepo(t, map[string]string{"package.json": `{"scripts":{"test":"` + runner + `"}}`, "src/kept.js": "export const x = 1\n"})
	r.write("src/star-values.ts", "export const x = 1\n")
	r.write("src/lib/index.js", "export const x = 1\n")
	r.write("src/star.test.js", importTest("./star-values"))
	r.write("src/lib.test.js", importTest("./lib"))
	return r
}

func newCode(r verdictRepo, t *testing.T) []string {
	t.Helper()
	_, stdout, _ := runRedcheckCapturing(t, buildCLI(t), r.dir, "--json")
	out := []string{}
	for _, v := range parseSingleJSONObject(t, stdout)["new_code"].([]any) {
		out = append(out, v.(string))
	}
	return out
}

func TestRedcheckSaysWhyAJSTestFileDidNotLoad(t *testing.T) {
	for _, runner := range []string{"vitest run", "jest"} {
		t.Run(runner, func(t *testing.T) {
			r := loaderRepo(t, runner)
			r.write("src/old.test.js", "test('old', () => {})\n")
			r.write("src/wrong.test.js", importTest("./nowhere"))
			r.write("src/dep.test.js", importTest("left-pad"))
			r.write("src/alias.test.js", importTest("@/star-values"))
			files := []string{"src/alias.test.js", "src/dep.test.js", "src/lib.test.js", "src/old.test.js", "src/star.test.js", "src/wrong.test.js"}
			line := func(spec, file string) string {
				if runner == "jest" {
					return "Cannot find module '" + spec + "' from '" + file + "'"
				}
				return "Failed to load url " + spec + " (resolved id: " + spec + ") in " + file + ". Does the file exist?"
			}
			want := map[string]string{
				"src/star.test.js":  "imports ./star-values" + addedReason,
				"src/lib.test.js":   "imports ./lib" + addedReason,
				"src/wrong.test.js": line("./nowhere", "src/wrong.test.js"),
				"src/dep.test.js":   line("left-pad", "src/dep.test.js"),
				"src/alias.test.js": line("@/star-values", "src/alias.test.js"),
			}
			v := r.redcheck()
			wantVerdict(t, v, 0, files, want)
			for file, reason := range want {
				if v.uncollected[file] != reason {
					t.Errorf("uncollected[%s] = %q, want exactly %q", file, v.uncollected[file], reason)
				}
			}
			if got, want := newCode(r, t), []string{"./lib", "./star-values"}; !reflect.DeepEqual(got, want) {
				t.Errorf("new_code = %v, want %v", got, want)
			}
		})
	}
}

func TestRedcheckWhenEveryJSTestFileImportsWhatTheChangeAdds(t *testing.T) {
	for _, runner := range []string{"vitest run", "jest"} {
		t.Run(runner, func(t *testing.T) {
			r := loaderRepo(t, runner)
			wantVerdict(t, r.redcheck(), 1, []string{"src/lib.test.js", "src/star.test.js"}, map[string]string{
				"src/star.test.js": "imports ./star-values" + addedReason,
				"src/lib.test.js":  "imports ./lib" + addedReason,
			})
			if got, want := newCode(r, t), []string{"./lib", "./star-values"}; !reflect.DeepEqual(got, want) {
				t.Errorf("new_code = %v, want %v", got, want)
			}
		})
	}
}

func TestRedcheckWhenNoJSTestFileCanLoad(t *testing.T) {
	r := loaderRepo(t, "vitest run")
	for _, rel := range []string{"src/star.test.js", "src/lib.test.js"} {
		if err := os.Remove(filepath.Join(r.dir, rel)); err != nil {
			t.Fatal(err)
		}
	}
	r.write("src/dep.test.js", importTest("left-pad"))
	wantVerdict(t, r.redcheck(), 2, []string{"src/dep.test.js"}, map[string]string{"src/dep.test.js": "Failed to load url left-pad"})
}

func TestRedcheckSaysWhyANodeTestFileDidNotLoad(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not on PATH")
	}
	r := newVerdictRepo(t, map[string]string{"m.mjs": "export const old = 1\n"})
	r.write("m.mjs", "export const old = 1\nexport const added = 2\n")
	r.write("fresh.js", "module.exports = 1\n")
	r.write("fresh.mjs", "export default 1\n")
	head := "import {test} from 'node:test'\n"
	r.write("cjs.test.js", "const {test} = require('node:test')\nrequire('./fresh')\ntest('a', () => {})\n")
	r.write("esm.test.mjs", head+"import './fresh.mjs'\ntest('b', () => {})\n")
	r.write("export.test.mjs", head+"import {added} from './m.mjs'\ntest('c', () => added)\n")
	r.write("dep.test.mjs", head+"import 'left-pad'\ntest('d', () => {})\n")
	r.write("old.test.js", "const {test} = require('node:test')\ntest('e', () => {})\n")
	v := r.redcheck()
	files := []string{"cjs.test.js", "dep.test.mjs", "esm.test.mjs", "export.test.mjs", "old.test.js"}
	// Under node a file that fails because the change adds its import stays red (#826 decides whether it should).
	wantVerdict(t, v, 0, files, map[string]string{"dep.test.mjs": "Cannot find package 'left-pad' imported from dep.test.mjs"})
	if want := []string{"cjs.test.js", "esm.test.mjs", "export.test.mjs"}; !reflect.DeepEqual(v.red, want) {
		t.Errorf("red = %v, want %v", v.red, want)
	}
	if got := newCode(r, t); len(got) != 0 {
		t.Errorf("new_code = %v, want none under node", got)
	}
	if got := strings.Join(v.uncollectedReasons(), "\n"); strings.Contains(got, "tpp-catch-") || strings.Contains(got, "tsp-redcheck-") {
		t.Errorf("a reason keeps a staging path: %s", got)
	}
}

func (a answer) uncollectedReasons() (out []string) {
	for _, reason := range a.uncollected {
		out = append(out, reason)
	}
	return out
}
