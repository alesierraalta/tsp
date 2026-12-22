package bench

import (
	"path/filepath"
	"strings"
	"testing"
)

// familyCase builds a defect case with a declared family.
func familyCase(name, family string, total, caught int) Result {
	r := defectCase(name, total, caught, caught)
	r.Family = family
	return r
}

// compareDirsSV compares two aggregates allowing different skill versions.
func compareDirsSV(t *testing.T, before, after Aggregate) Comparison {
	t.Helper()
	b := writeAggregate(t, filepath.Join(t.TempDir(), "before"), before)
	a := writeAggregate(t, filepath.Join(t.TempDir(), "after"), after)
	cmp, err := CompareWith(b, a, CompareOptions{SkillVersions: true})
	if err != nil {
		t.Fatal(err)
	}
	return cmp
}

// Task C: a family with under 5 paired cases reads "too few cases" with counts shown and no interval.
func TestFamilyTooFewCases(t *testing.T) {
	before := metricAggregate(
		familyCase("a", "time", 2, 0), familyCase("b", "time", 2, 0),
		familyCase("c", "security", 2, 1), familyCase("d", "security", 2, 1),
		familyCase("e", "security", 2, 1), familyCase("f", "security", 2, 1),
		familyCase("g", "security", 2, 1),
	)
	after := metricAggregate(
		familyCase("a", "time", 2, 2), familyCase("b", "time", 2, 2),
		familyCase("c", "security", 2, 1), familyCase("d", "security", 2, 1),
		familyCase("e", "security", 2, 1), familyCase("f", "security", 2, 1),
		familyCase("g", "security", 2, 1),
	)
	cmp := compareDirs(t, before, after)
	md := cmp.Markdown()
	if !strings.Contains(md, "## Families") {
		t.Fatalf("markdown must contain a ## Families section:\n%s", md)
	}
	if !strings.Contains(md, "too few cases") {
		t.Fatalf("markdown must show 'too few cases' for the time family (2 cases):\n%s", md)
	}
}

// Task C: a family with 5+ cases gets a paired interval and a verdict.
func TestFamilyVerdict(t *testing.T) {
	before := metricAggregate(
		familyCase("a", "time", 2, 0), familyCase("b", "time", 2, 0), familyCase("c", "time", 2, 0),
		familyCase("d", "time", 2, 0), familyCase("e", "time", 2, 0),
		familyCase("f", "security", 2, 1), familyCase("g", "security", 2, 1),
	)
	after := metricAggregate(
		familyCase("a", "time", 2, 2), familyCase("b", "time", 2, 2), familyCase("c", "time", 2, 2),
		familyCase("d", "time", 2, 2), familyCase("e", "time", 2, 2),
		familyCase("f", "security", 2, 1), familyCase("g", "security", 2, 1),
	)
	cmp := compareDirs(t, before, after)
	md := cmp.Markdown()
	if !strings.Contains(md, "## Families") {
		t.Fatalf("markdown must contain a ## Families section:\n%s", md)
	}
	if !strings.Contains(md, "time") {
		t.Fatalf("markdown must name the time family:\n%s", md)
	}
	if !strings.Contains(md, "exploratory") {
		t.Fatalf("markdown must state families are exploratory:\n%s", md)
	}
}

// Task D: most-moved cases are ordered by absolute caught-rate change, ties by name.
func TestMostMovedCasesOrdering(t *testing.T) {
	before := metricAggregate(
		familyCase("zeta", "time", 2, 0), familyCase("alpha", "time", 2, 0),
		familyCase("beta", "time", 2, 0), familyCase("gamma", "time", 2, 0),
		familyCase("delta", "time", 2, 0), familyCase("epsilon", "time", 2, 0),
	)
	after := metricAggregate(
		familyCase("zeta", "time", 2, 2), familyCase("alpha", "time", 2, 2),
		familyCase("beta", "time", 2, 0), familyCase("gamma", "time", 2, 0),
		familyCase("delta", "time", 2, 0), familyCase("epsilon", "time", 2, 0),
	)
	cmp := compareDirs(t, before, after)
	md := cmp.Markdown()
	if !strings.Contains(md, "## Most-moved cases") {
		t.Fatalf("markdown must contain a ## Most-moved cases section:\n%s", md)
	}
	// Both zeta and alpha moved from 0/2 to 2/2 (rate 0.0 → 1.0, change +1.0).
	// Ties are broken by name: alpha before zeta.
	alphaIdx := strings.Index(md, "| alpha |")
	zetaIdx := strings.Index(md, "| zeta |")
	if alphaIdx < 0 || zetaIdx < 0 {
		t.Fatalf("markdown must list both alpha and zeta as movers:\n%s", md)
	}
	if alphaIdx > zetaIdx {
		t.Fatalf("alpha must come before zeta (tie broken by name):\n%s", md)
	}
}

// Task D: "none moved" when no case's caught rate changed.
func TestMostMovedCasesNoneMoved(t *testing.T) {
	before := metricAggregate(
		familyCase("a", "time", 2, 1), familyCase("b", "time", 2, 1),
		familyCase("c", "time", 2, 1), familyCase("d", "time", 2, 1),
		familyCase("e", "time", 2, 1),
	)
	after := metricAggregate(
		familyCase("a", "time", 2, 1), familyCase("b", "time", 2, 1),
		familyCase("c", "time", 2, 1), familyCase("d", "time", 2, 1),
		familyCase("e", "time", 2, 1),
	)
	cmp := compareDirs(t, before, after)
	md := cmp.Markdown()
	if !strings.Contains(md, "none moved") {
		t.Fatalf("markdown must say 'none moved' when no case changed:\n%s", md)
	}
}

// Task E: a skill file opened in one arm only is called out.
func TestSkillFilesOpenedInOneArmOnly(t *testing.T) {
	before := metricAggregate(
		Result{Case: "a", Total: 2, Caught: 1, Found: 1, PlanFound: true, SkillReads: []string{"test-strategy/SKILL.md", "extra/SKILL.md"}},
		Result{Case: "b", Total: 2, Caught: 1, Found: 1, PlanFound: true, SkillReads: []string{"test-strategy/SKILL.md"}},
		Result{Case: "c", Total: 2, Caught: 1, Found: 1, PlanFound: true, SkillReads: []string{"test-strategy/SKILL.md"}},
		Result{Case: "d", Total: 2, Caught: 1, Found: 1, PlanFound: true, SkillReads: []string{"test-strategy/SKILL.md"}},
		Result{Case: "e", Total: 2, Caught: 1, Found: 1, PlanFound: true, SkillReads: []string{"test-strategy/SKILL.md"}},
	)
	after := metricAggregate(
		Result{Case: "a", Total: 2, Caught: 1, Found: 1, PlanFound: true, SkillReads: []string{"test-strategy/SKILL.md"}},
		Result{Case: "b", Total: 2, Caught: 1, Found: 1, PlanFound: true, SkillReads: []string{"test-strategy/SKILL.md"}},
		Result{Case: "c", Total: 2, Caught: 1, Found: 1, PlanFound: true, SkillReads: []string{"test-strategy/SKILL.md"}},
		Result{Case: "d", Total: 2, Caught: 1, Found: 1, PlanFound: true, SkillReads: []string{"test-strategy/SKILL.md"}},
		Result{Case: "e", Total: 2, Caught: 1, Found: 1, PlanFound: true, SkillReads: []string{"test-strategy/SKILL.md"}},
	)
	cmp := compareDirs(t, before, after)
	md := cmp.Markdown()
	if !strings.Contains(md, "## Skill files read") {
		t.Fatalf("markdown must contain a ## Skill files read section:\n%s", md)
	}
	if !strings.Contains(md, "extra/SKILL.md") {
		t.Fatalf("markdown must call out extra/SKILL.md opened only in the before arm:\n%s", md)
	}
}

// Task E: "not recorded" when an arm has no skill reads recorded.
func TestSkillFilesNotRecorded(t *testing.T) {
	before := metricAggregate(
		Result{Case: "a", Total: 2, Caught: 1, Found: 1, PlanFound: true},
		Result{Case: "b", Total: 2, Caught: 1, Found: 1, PlanFound: true},
		Result{Case: "c", Total: 2, Caught: 1, Found: 1, PlanFound: true},
		Result{Case: "d", Total: 2, Caught: 1, Found: 1, PlanFound: true},
		Result{Case: "e", Total: 2, Caught: 1, Found: 1, PlanFound: true},
	)
	after := metricAggregate(
		Result{Case: "a", Total: 2, Caught: 1, Found: 1, PlanFound: true, SkillReads: []string{"test-strategy/SKILL.md"}},
		Result{Case: "b", Total: 2, Caught: 1, Found: 1, PlanFound: true, SkillReads: []string{"test-strategy/SKILL.md"}},
		Result{Case: "c", Total: 2, Caught: 1, Found: 1, PlanFound: true, SkillReads: []string{"test-strategy/SKILL.md"}},
		Result{Case: "d", Total: 2, Caught: 1, Found: 1, PlanFound: true, SkillReads: []string{"test-strategy/SKILL.md"}},
		Result{Case: "e", Total: 2, Caught: 1, Found: 1, PlanFound: true, SkillReads: []string{"test-strategy/SKILL.md"}},
	)
	cmp := compareDirs(t, before, after)
	md := cmp.Markdown()
	if !strings.Contains(md, "## Skill files read") {
		t.Fatalf("markdown must contain a ## Skill files read section:\n%s", md)
	}
	if !strings.Contains(md, "not recorded") {
		t.Fatalf("markdown must say 'not recorded' when one arm has no skill reads:\n%s", md)
	}
}
