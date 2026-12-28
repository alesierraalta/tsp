package selector

import "testing"

func TestBuild(t *testing.T) {
	b := NewBuilder()
	filters := []Filter{
		{Label: "app", Op: Eq, Values: []string{"checkout"}},
		{Label: "env", Op: In, Values: []string{"prod", "staging"}},
		{Label: "tier", Op: NotEq, Values: []string{"batch"}},
	}
	want := `{app="checkout",env=~"prod|staging",tier!="batch"}`
	for range 2 {
		got, err := b.Build(filters)
		if err != nil || got != want {
			t.Fatalf("got %s (%v), want %s", got, err, want)
		}
	}
}

func TestBuildRejects(t *testing.T) {
	bad := []Filter{
		{Label: "1x", Op: Eq, Values: []string{"a"}},
		{Label: "app", Op: Eq},
		{Label: "app", Op: In},
	}
	for _, f := range bad {
		if _, err := NewBuilder().Build([]Filter{f}); err == nil {
			t.Fatalf("accepted %+v", f)
		}
	}
}
