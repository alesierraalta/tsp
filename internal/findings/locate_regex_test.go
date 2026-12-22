package findings

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// A regular expression literal must never hide a later test: the old scanner treated quotes,
// backticks and comment markers inside a regex as the start of a string or a comment, and every
// test after it became invisible.
func TestNodeBodyRegexLiterals(t *testing.T) {
	for _, tc := range []struct{ name, source, want string }{
		{"double quote in regex", "const re = /a\"b/; test(\"t-quote\", () => { assert.ok(1); });", "t-quote"},
		{"single quote in regex", "const re = /a'b/; test(\"t-squote\", () => { assert.ok(1); });", "t-squote"},
		{"backtick in regex", "const re = /a`b/; test(\"t-backtick\", () => { assert.ok(1); });", "t-backtick"},
		{"line comment marker in regex", "const re = /[//]/; test(\"t-slashslash\", () => { assert.ok(1); });", "t-slashslash"},
		{"block comment marker in regex", "const re = /[/*]/; test(\"t-slashstar\", () => { assert.ok(1); });", "t-slashstar"},
		{"escaped slash in regex", "const re = /a\\/b/; test(\"t-escape\", () => { assert.ok(1); });", "t-escape"},
		{"character class with quote and slash", "const re = /[/\"]/; test(\"t-class\", () => { assert.ok(1); });", "t-class"},
		{"regex after open paren", "f(/a\"b/, test(\"t-after-paren\", () => { assert.ok(1); }));", "t-after-paren"},
		{"regex after comma", "f(x, /a\"b/, test(\"t-after-comma\", () => { assert.ok(1); }));", "t-after-comma"},
		{"regex after equals", "const r = /a\"b/; test(\"t-after-eq\", () => { assert.ok(1); });", "t-after-eq"},
		{"regex after colon", "const o = { k: /a\"b/ }; test(\"t-after-colon\", () => { assert.ok(1); });", "t-after-colon"},
		{"regex after return", "function f() { return /a\"b/; } test(\"t-after-return\", () => { assert.ok(1); });", "t-after-return"},
		{"regex after arrow", "const f = () => /a\"b/; test(\"t-after-arrow\", () => { assert.ok(1); });", "t-after-arrow"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, _ := nodeBody(tc.source, tc.want)
			if body == "" {
				t.Fatalf("test %q not found", tc.want)
			}
			if !strings.Contains(body, "assert.ok(1)") {
				t.Fatalf("body does not cover the whole test: %q", body)
			}
		})
	}
}

// A division is not a regular expression: read as one, an unterminated regex would skip to the end
// of the file and hide the test that follows it.
func TestNodeBodyDivisionIsNotRegex(t *testing.T) {
	for _, tc := range []struct{ name, source, want string }{
		{"division between identifiers", "const x = a / b / c; test(\"t-div1\", () => { assert.ok(1); });", "t-div1"},
		{"division after close paren", "f() / 2; test(\"t-div2\", () => { assert.ok(1); });", "t-div2"},
		{"division after close bracket", "arr[0] / 2; test(\"t-div3\", () => { assert.ok(1); });", "t-div3"},
		{"division after number", "const x = 2 / 3; test(\"t-div4\", () => { assert.ok(1); });", "t-div4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, _ := nodeBody(tc.source, tc.want)
			if body == "" {
				t.Fatalf("test %q not found", tc.want)
			}
			if !strings.Contains(body, "assert.ok(1)") {
				t.Fatalf("body does not cover the whole test: %q", body)
			}
		})
	}
}

// A template literal can hold a nested template in a ${...} interpolation; the old quotedEnd stopped
// at the inner backtick and the rest of the file was read as code.
func TestNodeBodyNestedTemplates(t *testing.T) {
	for _, tc := range []struct{ name, source, want string }{
		{"nested template", "const s = `a${`b`}c`; test(\"t-nested\", () => { assert.ok(1); });", "t-nested"},
		{"quote inside nested template", "const s = `a${`b\"c`}d`; test(\"t-nested-quote\", () => { assert.ok(1); });", "t-nested-quote"},
		{"template after regex", "const re = /a\"b/; const s = `x${`y`}z`; test(\"t-after-both\", () => { assert.ok(1); });", "t-after-both"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, _ := nodeBody(tc.source, tc.want)
			if body == "" {
				t.Fatalf("test %q not found", tc.want)
			}
			if !strings.Contains(body, "assert.ok(1)") {
				t.Fatalf("body does not cover the whole test: %q", body)
			}
		})
	}
}

// A test name that only appears inside a string, a comment or a regular expression is not a test.
func TestNodeBodyIgnoresNamesInLiterals(t *testing.T) {
	for _, tc := range []struct{ name, source, hidden, real string }{
		{"string", "const s = \"test(\\\"fake-string\\\", () => {})\"; test(\"real-string\", () => { assert.ok(1); });", "fake-string", "real-string"},
		{"line comment", "// test(\"fake-comment\", () => {})\ntest(\"real-comment\", () => { assert.ok(1); });", "fake-comment", "real-comment"},
		{"block comment", "/* test(\"fake-block\", () => {}) */ test(\"real-block\", () => { assert.ok(1); });", "fake-block", "real-block"},
		{"regex", "const re = /test\\(\"fake-regex\\\", \\(\\) => \\{\\}\\)/; test(\"real-regex\", () => { assert.ok(1); });", "fake-regex", "real-regex"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if body, _ := nodeBody(tc.source, tc.hidden); body != "" {
				t.Fatalf("name %q inside a %s must not be found, got body %q", tc.hidden, tc.name, body)
			}
			if body, _ := nodeBody(tc.source, tc.real); body == "" {
				t.Fatalf("real test %q not found", tc.real)
			}
		})
	}
}

// The body fingerprint must cover the whole test when the body holds a regular expression with an
// unbalanced paren: the old inner loop counted the paren inside the regex, so the body never ended
// (open paren) or ended at the wrong place (close paren).
func TestNodeBodyBodyEndsAfterRegex(t *testing.T) {
	source := "test(\"t-open\", () => { const re = /(/; assert.match(\"x\", re); }); test(\"t-after-open\", () => { assert.ok(1); });"
	body, _ := nodeBody(source, "t-open")
	if body == "" || !strings.Contains(body, "assert.match(\"x\", re); })") || strings.Contains(body, "t-after-open") {
		t.Fatalf("body does not cover exactly the whole test: %q", body)
	}
	if body, _ := nodeBody(source, "t-after-open"); body == "" {
		t.Fatal("test after the regex body not found")
	}
	source = "test(\"t-close\", () => { const re = /)/; assert.ok(re); }); test(\"t-after-close\", () => { assert.ok(1); });"
	body, _ = nodeBody(source, "t-close")
	if body == "" || !strings.Contains(body, "assert.ok(re); })") || strings.Contains(body, "t-after-close") {
		t.Fatalf("body does not cover exactly the whole test: %q", body)
	}
	if body, _ := nodeBody(source, "t-after-close"); body == "" {
		t.Fatal("test after the regex body not found")
	}
}

// piTestNames enumerates the top level test("...") names of the real pi suite without using
// nodeBody, so the test below checks the scanner against an independent reading of the file.
func piTestNames(t *testing.T) (string, []string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "assets", "hosts", "pi", "tsp.test.mjs"))
	if err != nil {
		t.Fatal(err)
	}
	source := string(data)
	re := regexp.MustCompile(`(?m)^test\("((?:[^"\\]|\\.)*)"`)
	matches := re.FindAllStringSubmatch(source, -1)
	if len(matches) == 0 {
		t.Fatal("no top level tests enumerated in the pi suite")
	}
	var names []string
	for _, m := range matches {
		names = append(names, decodeJSString(m[1], '"'))
	}
	return source, names
}

func decodeJSString(literal string, quote byte) string {
	var decoded strings.Builder
	for remaining := literal; remaining != ""; {
		value, _, tail, err := strconv.UnquoteChar(remaining, quote)
		if err != nil {
			break
		}
		decoded.WriteRune(value)
		remaining = tail
	}
	if decoded.Len() > 0 {
		return decoded.String()
	}
	return literal
}

// Every top level test of the real pi suite must be found; the old scanner lost 112 of them to
// regular expressions such as /\\u001b\\[[0-9;?]*[ -/]*[@-~]/.
func TestNodeBodyFindsEveryTestInPISuite(t *testing.T) {
	source, names := piTestNames(t)
	var missing []string
	for _, name := range names {
		if body, _ := nodeBody(source, name); body == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("%d of %d tests not found, first: %q", len(missing), len(names), missing[0])
	}
}

// Unterminated input must never loop forever or panic, however the file is cut. The cuts land at
// regular intervals and right after the opening quote of a few test names: an unterminated name
// literal used to panic the old scanner with a slice bounds error.
func TestNodeBodyTruncatedInput(t *testing.T) {
	source, names := piTestNames(t)
	probe := names[len(names)/2]
	var cuts []int
	for i := 0; i <= len(source); i += 8192 {
		cuts = append(cuts, i)
	}
	re := regexp.MustCompile(`(?m)^test\("`)
	for n, m := range re.FindAllStringIndex(source, -1) {
		if n == 10 {
			break
		}
		cuts = append(cuts, m[1])
	}
	for _, i := range cuts {
		truncated := source[:i]
		nodeBody(truncated, probe)
		nodeBody(truncated, "no such test")
	}
}

func FuzzNodeBodyNeverPanics(f *testing.F) {
	data, err := os.ReadFile(filepath.Join("..", "..", "assets", "hosts", "pi", "tsp.test.mjs"))
	if err == nil {
		f.Add(string(data))
	}
	f.Add(`test("a", () => { const re = /"/; assert.match("x", re); });`)
	f.Add("const s = `a${`b`}c`; test(\"b\", () => {});")
	f.Add("test(\"unterminated")
	f.Add(`test("`)
	f.Fuzz(func(t *testing.T, source string) {
		nodeBody(source, "a")
		nodeBody(source, "b")
		nodeBody(source, "")
	})
}
