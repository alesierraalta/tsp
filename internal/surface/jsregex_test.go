package surface

import (
	"slices"
	"strings"
	"testing"
)

// A slash after the head of a control statement opens a regex, so its text is not code.
func TestJSSkipSpansRegexAfterControlHead(t *testing.T) {
	for _, tc := range []struct{ name, source, regex string }{
		{"if", `if (ok) /test("fake", () => {})/.test(s); test("real", () => {});`, `/test("fake", () => {})/`},
		{"close paren in regex", `test("a", () => { if (ok) /)/.test(s); });`, `/)/`},
		{"nested parens", `if (a(b)) /x)/.test(s);`, `/x)/`},
		{"for", `for (;;) /x)/.test(s);`, `/x)/`},
		{"for await", `for await (const a of b) /x)/.test(a);`, `/x)/`},
		{"while", `while (ok) /x)/.test(s);`, `/x)/`},
		{"switch", `switch (a) /x)/`, `/x)/`},
		{"catch", `catch (e) /x)/`, `/x)/`},
		{"with", `with (o) /x)/.test(s);`, `/x)/`},
		{"inside interpolation", "s = `${() => { if (a) /x)/.test(s) }}`; if (b) /y)/.test(s);", `/y)/`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var skipped []string
			for _, s := range JSSkipSpans(tc.source) {
				skipped = append(skipped, tc.source[s.Start:s.End])
			}
			if !slices.Contains(skipped, tc.regex) {
				t.Fatalf("regex %q not skipped, got %q", tc.regex, strings.Join(skipped, " | "))
			}
		})
	}
}

// After a call or a grouping paren a slash still divides.
func TestJSSkipSpansDivisionAfterParen(t *testing.T) {
	for _, source := range []string{
		`f(x) / 2 / 3`,
		`(a + b) / 2 / 3`,
		`obj.if(x) / 2 / 3`,
		`obj?.while(x) / 2 / 3`,
		`p.catch(x) / 2 / 3`,
		`this.#for(x) / 2 / 3`,
		`if (f(x) / 2 / 3) {}`,
		`if (a) b((c) / 2 / 3)`,
		`await (x) / 2 / 3`,
	} {
		if spans := JSSkipSpans(source); len(spans) != 0 {
			t.Errorf("%q: division read as a literal: %v", source, spans)
		}
	}
}
