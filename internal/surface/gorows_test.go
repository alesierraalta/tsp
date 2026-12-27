package surface

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// goRows probes one new Go file and returns each row as "function: input origin > sink".
func goRows(t *testing.T, src string) []string {
	t.Helper()
	diff := fmt.Sprintf("diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -0,0 +1,%d @@\n", strings.Count(src, "\n"))
	for _, line := range strings.Split(strings.TrimSuffix(src, "\n"), "\n") {
		diff += "+" + line + "\n"
	}
	report, err := Run(context.Background(), Options{Cwd: "/repo", Deps: fakeDeps(map[string]string{"a.go": src}, diff)})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range report.Rows {
		got = append(got, fmt.Sprintf("%s: %s %s > %s", r.Function, r.Input, r.Origin, r.Sink))
	}
	return got
}

func TestGoRowsFollowEveryNameOfAVarDeclaration(t *testing.T) {
	got := goRows(t, `package a

import "os"

func pair(p string) (string, string) { return p, p }

func both(in string) {
	var a, b = pair(in)
	_ = a
	os.ReadFile(b)
}

func each(in string) {
	var a, b = "fixed", in
	os.Remove(a)
	os.ReadFile(b)
}
`)
	want := []string{"both: in param > os.ReadFile", "each: in param > os.ReadFile"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestGoRowsKeepAClosureParameterInsideTheClosure(t *testing.T) {
	got := goRows(t, `package a

import "os"

func shadow() {
	path := "/etc/fixed"
	each := func(path string) { os.Remove(path) }
	each("x")
	os.ReadFile(path)
}

func outer(in string) {
	func(name string) { os.Remove(in + name) }("x")
	os.ReadFile(in)
}

func assigned(in string) {
	path := "/etc/fixed"
	func() { path = in }()
	os.ReadFile(path)
}

func rechecked(in string) {
	if in == "" {
		return
	}
	func(in string) { os.Remove(in) }("x")
	os.ReadFile(in)
}
`)
	want := []string{
		"shadow: path param > os.Remove",
		"outer: in param > os.Remove", "outer: name param > os.Remove", "outer: in param > os.ReadFile",
		"assigned: in param > os.ReadFile",
		"rechecked: in param > os.Remove", "rechecked: in param > os.ReadFile",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q,\nwant %q", got, want)
	}
}

func TestGoRowsReadOnlyARequestQueryAsHTTPInput(t *testing.T) {
	got := goRows(t, `package a

import (
	"net/url"
	"os"
)

type store struct{}

func (store) Query(text string, args ...any) string { return "" }

var db store

func fixed() { os.ReadFile(db.Query("select 1")) }

func carried(id string) { os.ReadFile(db.Query("select 1", id)) }

var page url.URL

func request() { os.ReadFile(page.Query().Get("p")) }
`)
	want := []string{"carried: id param > os.ReadFile", "request: Query http > os.ReadFile"}
	for _, w := range want {
		if !slices.Contains(got, w) {
			t.Errorf("missing %q in %q", w, got)
		}
	}
	for _, g := range got {
		if strings.HasPrefix(g, "fixed:") || strings.HasPrefix(g, "carried: Query") {
			t.Errorf("not HTTP input: %q", g)
		}
	}
}

func TestGoRowsReadInAsATimeZoneOnlyWhereTimeIsUsed(t *testing.T) {
	if got := goRows(t, `package a

type set struct{}

func (set) In(key string) bool { return true }

func member(s set, key string) bool { return s.In(key) }
`); len(got) != 0 {
		t.Errorf("a set gave %q", got)
	}
	got := goRows(t, `package a

import "time"

func local(loc *time.Location) time.Time { return time.Now().In(loc) }
`)
	if len(got) != 1 || !strings.HasPrefix(got[0], "local: loc param") {
		t.Errorf("a time zone gave %q", got)
	}
}
