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

// Defect: a raw pipe in a family, case or file name splits a Markdown table cell in two. Cell
// values must be escaped so the printed tables keep their shape.
func TestMarkdownEscapesPipeInFamilyMoverAndSkillFileNames(t *testing.T) {
	before := metricAggregate(
		Result{Case: "m|v", Total: 2, Caught: 0, Found: 0, PlanFound: true, Family: "sec|urity", SkillReads: []string{"x|y/SKILL.md"}},
		familyCase("b", "sec|urity", 2, 1), familyCase("c", "sec|urity", 2, 1),
		familyCase("d", "sec|urity", 2, 1), familyCase("e", "sec|urity", 2, 1),
		familyCase("f", "sec|urity", 2, 1),
	)
	after := metricAggregate(
		Result{Case: "m|v", Total: 2, Caught: 2, Found: 2, PlanFound: true, Family: "sec|urity", SkillReads: []string{"x|y/SKILL.md"}},
		familyCase("b", "sec|urity", 2, 1), familyCase("c", "sec|urity", 2, 1),
		familyCase("d", "sec|urity", 2, 1), familyCase("e", "sec|urity", 2, 1),
		familyCase("f", "sec|urity", 2, 1),
	)
	cmp := compareDirs(t, before, after)
	md := cmp.Markdown()
	for _, want := range []string{"| sec\\|urity |", "| m\\|v |", "| x\\|y/SKILL.md |"} {
		if !strings.Contains(md, want) {
			t.Fatalf("markdown must escape the pipe in %q so the table keeps its shape:\n%s", want, md)
		}
	}
}

// Defect: control cases have no keyed defect and no declared family, so grouping them publishes
// a phantom "unclassified" family row of zeros in every comparison. familyTotals in reading.go
// keeps controls out of the family split; the comparison must too.
func TestFamiliesExcludesControlCasesFromSplit(t *testing.T) {
	before := metricAggregate(
		familyCase("a", "time", 2, 1), familyCase("b", "time", 2, 1), familyCase("c", "time", 2, 1),
		familyCase("d", "time", 2, 1), familyCase("e", "time", 2, 1),
		controlCase("ctrl1", 0), controlCase("ctrl2", 1),
	)
	after := metricAggregate(
		familyCase("a", "time", 2, 1), familyCase("b", "time", 2, 1), familyCase("c", "time", 2, 1),
		familyCase("d", "time", 2, 1), familyCase("e", "time", 2, 1),
		controlCase("ctrl1", 0), controlCase("ctrl2", 1),
	)
	cmp := compareDirs(t, before, after)
	md := cmp.Markdown()
	if strings.Contains(md, "| unclassified |") {
		t.Fatalf("a family made only of control cases must not publish an unclassified row:\n%s", md)
	}
}

// Guard: a defect case that predates families still belongs in the unclassified bucket, with its
// own counts — only control-only groups disappear.
func TestFamiliesKeepsUnclassifiedDefectCases(t *testing.T) {
	before := metricAggregate(
		familyCase("a", "time", 2, 1), familyCase("b", "time", 2, 1), familyCase("c", "time", 2, 1),
		familyCase("d", "time", 2, 1), familyCase("e", "time", 2, 1),
		defectCase("old", 2, 1, 1),
	)
	after := metricAggregate(
		familyCase("a", "time", 2, 1), familyCase("b", "time", 2, 1), familyCase("c", "time", 2, 1),
		familyCase("d", "time", 2, 1), familyCase("e", "time", 2, 1),
		defectCase("old", 2, 2, 2),
	)
	cmp := compareDirs(t, before, after)
	md := cmp.Markdown()
	if !strings.Contains(md, "| unclassified | 1 | 2 | 1/2 | 2/2 |") {
		t.Fatalf("the defect case without a family must appear in unclassified with its counts:\n%s", md)
	}
}

// Defect: when the two readings disagree on a case's family (one arm predates families, or a key
// changed), the case silently leaves the family split and the table shows rows of zeros with no
// explanation. The page must say how many cases the split leaves out.
func TestFamiliesDisclosesCasesWithDifferentFamilyBetweenArms(t *testing.T) {
	before := metricAggregate(
		familyCase("a", "time", 2, 1), familyCase("b", "security", 2, 1), familyCase("c", "security", 2, 1),
		familyCase("d", "security", 2, 1), familyCase("e", "security", 2, 1), familyCase("f", "security", 2, 1),
	)
	after := metricAggregate(
		familyCase("a", "security", 2, 1), familyCase("b", "security", 2, 1), familyCase("c", "security", 2, 1),
		familyCase("d", "security", 2, 1), familyCase("e", "security", 2, 1), familyCase("f", "security", 2, 1),
	)
	cmp := compareDirs(t, before, after)
	md := cmp.Markdown()
	if !strings.Contains(md, "whose family differs between the two readings") {
		t.Fatalf("the families section must disclose the cases whose family differs between the arms:\n%s", md)
	}
}

// Defect: the family bootstrap must print the same bounds every time a pair of readings is
// compared — the seed is fixed for exactly that. compareFamily ranged the case map directly, so
// Go's randomized map order fed a different case order into the resampling and the printed
// intervals moved between runs of the same comparison.
func TestFamilyIntervalIsDeterministicAcrossRuns(t *testing.T) {
	beforeCases := make([]Result, 0, 12)
	afterCases := make([]Result, 0, 12)
	for i := 0; i < 12; i++ {
		name := string(rune('a' + i))
		// Varied totals keep the resampled differences fine-grained: with equal denominators
		// the draws take so few distinct values that the printed bounds cannot move.
		beforeCases = append(beforeCases, familyCase(name, "time", 10+i, i%3))
		afterCases = append(afterCases, familyCase(name, "time", 10+i, (i+1)%3))
	}
	before := metricAggregate(beforeCases...)
	after := metricAggregate(afterCases...)
	first := compareDirs(t, before, after)
	second := compareDirs(t, before, after)
	if len(first.Families) != len(second.Families) {
		t.Fatalf("family count differs between runs: %d vs %d", len(first.Families), len(second.Families))
	}
	for i := range first.Families {
		f1, f2 := first.Families[i], second.Families[i]
		if f1.Low != f2.Low || f1.High != f2.High || f1.AdjLow != f2.AdjLow || f1.AdjHigh != f2.AdjHigh {
			t.Fatalf("family %q interval not deterministic: run 1 [%+.4f, %+.4f] adj [%+.4f, %+.4f], run 2 [%+.4f, %+.4f] adj [%+.4f, %+.4f]",
				f1.Name, f1.Low, f1.High, f1.AdjLow, f1.AdjHigh, f2.Low, f2.High, f2.AdjLow, f2.AdjHigh)
		}
	}
}
