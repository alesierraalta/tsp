package main

import (
	"strings"
	"testing"
)

const jsCheck = "test('a', () => {})\n"

func TestRedcheckNamesATestOnlyACustomPatternSelects(t *testing.T) {
	const python, unread = "only a custom python_files pattern, set under svc", "the custom test pattern in "
	cases := []struct {
		name, config, body string
		file, check        string
		reason             string
	}{
		{"pytest in a subdirectory", "svc/pytest.ini", "[pytest]\npython_files = check_*.py\n", "svc/tests/check_api.py", "def test_f():\n    pass\n", python},
		{"jest in package.json", "package.json", `{"jest":{"testMatch":["**/*.check.js"]}}`, "api.check.js", jsCheck, unread + "package.json"},
		{"jest config file", "web/jest.config.js", "module.exports = { testMatch: ['**/?(*.)+(check).js'] }\n", "web/src/api.check.js", jsCheck, unread + "web/jest.config.js"},
		{"jest testRegex", "jest.config.json", `{"testRegex":"\\.check\\.js$"}`, "api.check.js", jsCheck, unread + "jest.config.json"},
		{"vitest include", "vitest.config.js", "export default { test: { include: ['**/*.check.js'] } }\n", "src/api.check.js", jsCheck, unread + "vitest.config.js"},
		{"vite include outside test", "vite.config.ts", "export default { optimizeDeps: { include: ['x'] } }\n", "api.check.js", jsCheck, ""},
		{"python pattern that does not select it", "svc/pytest.ini", "[pytest]\npython_files = check_*.py\n", "svc/api.py", "def test_f():\n    pass\n", ""},
		{"source beside a custom pattern", "package.json", `{"jest":{"testMatch":["**/*.js"]}}`, "api.js", "module.exports = /a/.test('a')\n", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newVerdictRepo(t, map[string]string{c.config: c.body})
			r.write(c.file, c.check)
			code, stdout, stderr := runRedcheckCapturing(t, buildCLI(t), r.dir, "--json")
			if code != 1 {
				t.Errorf("exit = %d, want 1 as before: %s %s", code, stdout, stderr)
			}
			named := strings.Contains(stdout, `"file":"`+c.file+`"`)
			if c.reason == "" {
				if named {
					t.Fatalf("named: %s", stdout)
				}
				return
			}
			if !named || !strings.Contains(stdout, c.reason) || !strings.Contains(stdout, `"test_files":[]`) {
				t.Fatalf("want %s named with %q: %s", c.file, c.reason, stdout)
			}
			_, text, _ := runRedcheckCapturing(t, buildCLI(t), r.dir)
			if !strings.Contains(text, "could not collect: "+c.file) || !strings.Contains(text, "no changed test file was judged") {
				t.Fatalf("text does not name it: %s", text)
			}
		})
	}
}

func TestRecordNamesATestOnlyACustomPatternSelects(t *testing.T) {
	r := newVerdictRepo(t, map[string]string{"package.json": `{"jest":{"testMatch":["**/*.check.js"]}}`})
	r.write("api.check.js", jsCheck)
	commitIn(t, r)
	out, code := recordRound(t, r)
	if code != 1 || !strings.Contains(out, "could not collect: api.check.js (not judged: it holds tests, and the custom test pattern in package.json") {
		t.Fatalf("exit %d:\n%s", code, out)
	}
}
