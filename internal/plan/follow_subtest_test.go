package plan

import "testing"

func TestFollowReadsASubtestRowFromItsParent(t *testing.T) {
	fixed := Proven{File: "a_test.go", Test: "TestA", Status: "fixed"}
	for _, pin := range []string{
		"a_test.go :: TestA/allowed_path,_disallowed_method", "`a_test.go :: TestA/one`", "`a_test.go` :: `TestA/one`",
		"a_test.go :: TestA / one is ready when it is set", "a_test.go :: TestA (subtests Route, Mount)",
		"a_test.go :: `TestA` (subtest one)", "a_test.go :: TestA/one; a_test.go :: TestA/two",
	} {
		if got, left := followOne(t, pin, "Open (red)", fixed); got != "fixed" || len(left) != 0 {
			t.Errorf("%q stayed %q, left %v", pin, got, left)
		}
	}
}

func TestFollowLeavesASubtestRowItCannotProve(t *testing.T) {
	fixed := Proven{File: "a_test.go", Test: "TestA", Status: "fixed"}
	for pin, proven := range map[string][]Proven{
		"a_test.go :: TestAB/one":                       {fixed},
		"a_test.go :: TestA (only when Ana agrees)":     {fixed},
		"a_test.go :: TestA/one, TestB/two":             {fixed},
		"b_test.go :: TestA/one":                        {fixed},
		"a.test.js :: TestA/one":                        {{File: "a.test.js", Test: "TestA", Status: "fixed"}},
		"a_test.go :: TestA/one is what is rejected":    {{File: "a_test.go", Test: "TestA", Status: "rejected", Reason: "r"}},
		"a_test.go :: TestA/one is nothing that proves": {{File: "a_test.go", Test: "TestA"}},
	} {
		if got, left := followOne(t, pin, "open", proven...); got != "open" || len(left) != 0 {
			t.Errorf("%q became %q, left %v", pin, got, left)
		}
	}
	// The parent may fail because of another subtest, so a settled row is not reopened.
	if got, left := followOne(t, "a_test.go :: TestA/one", "fixed", Proven{File: "a_test.go", Test: "TestA", Status: "open"}); got != "fixed" || len(left) != 0 {
		t.Errorf("a settled subtest row became %q, left %v", got, left)
	}
}
