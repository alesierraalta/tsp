package bench

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
)

// familyBootstrapResamples and familyBootstrapSeed follow the same reproducibility convention as
// the metric engine: a fixed seed so one pair of readings always prints the same bounds.
const (
	familyBootstrapResamples = 10000
	familyBootstrapSeed      = 768
	familyMinPairedCases     = 5
)

// FamilyComparison holds the caught-over-defects comparison for one declared family.
type FamilyComparison struct {
	Name                 string
	Cases                int
	DefectsBefore        int
	DefectsAfter         int
	CaughtBefore         int
	CaughtAfter          int
	Difference           float64
	Low, High            float64
	IntervalAvailable    bool
	AdjLow, AdjHigh      float64
	AdjIntervalAvailable bool
	Verdict              string
	// draws are the sorted bootstrap differences, kept unexported so the Bonferroni pass can
	// derive the adjusted interval from the same draws as the 95% one.
	draws []float64
}

// CaseMover is one case whose caught rate moved between the two readings.
type CaseMover struct {
	Case         string
	Family       string
	CaughtBefore int
	TotalBefore  int
	CaughtAfter  int
	TotalAfter   int
	RateBefore   float64
	RateAfter    float64
	Change       float64 // after rate minus before rate
}

// SkillFilesComparison holds the per-file skill-read comparison between two readings.
type SkillFilesComparison struct {
	// Files lists every file opened in either arm, with the share of recorded runs that opened it.
	Files []SkillFileShare
	// OnlyBefore lists files some before-arm run opened but no after-arm run did.
	OnlyBefore []string
	// OnlyAfter lists files some after-arm run opened but no before-arm run did.
	OnlyAfter []string
	// RecordedBefore and RecordedAfter are the number of runs that recorded skill reads in each arm.
	RecordedBefore int
	RecordedAfter  int
	// NotRecorded is set when either arm recorded no skill reads at all.
	NotRecorded string
	// SkillsDiffer is true when the two arms carried different skill content (different digests).
	SkillsDiffer bool
	// ChangedFilesUnknown is true when the skills differ but the aggregates do not say which files changed.
	ChangedFilesUnknown bool
}

// SkillFileShare is one skill file's share of recorded runs in each arm.
type SkillFileShare struct {
	Path        string
	BeforeShare float64 // share of before-arm recorded runs that opened this file
	AfterShare  float64
	BeforeCount int
	AfterCount  int
}

// compareFamilies splits both readings by declared family and compares caught over defects per
// family, using the same paired case resampling as the metric engine. Families are exploratory:
// a family is a slice of the corpus, not an independent experiment.
func compareFamilies(before, after Aggregate) []FamilyComparison {
	byBefore, byAfter := runsByCase(before.Cases), runsByCase(after.Cases)

	// Group cases by family. The family name comes from the Result, with the unclassified bucket
	// for cases that predate families, matching familyTotals in reading.go.
	beforeGroups := groupByFamily(byBefore)
	afterGroups := groupByFamily(byAfter)

	// Collect all family names in the declared order, then leftovers, then unclassified last.
	var names []string
	seen := map[string]bool{}
	for _, f := range Families {
		if _, ok := beforeGroups[f]; ok {
			names = append(names, f)
			seen[f] = true
		}
		if _, ok := afterGroups[f]; ok {
			if !seen[f] {
				names = append(names, f)
				seen[f] = true
			}
		}
	}
	// Leftover names (outside Families) sorted.
	var leftover []string
	for name := range beforeGroups {
		if !seen[name] && name != unclassifiedFamily {
			leftover = append(leftover, name)
		}
	}
	for name := range afterGroups {
		if !seen[name] && name != unclassifiedFamily {
			leftover = append(leftover, name)
		}
	}
	slices.Sort(leftover)
	names = append(names, leftover...)
	if _, ok := beforeGroups[unclassifiedFamily]; ok {
		names = append(names, unclassifiedFamily)
	} else if _, ok := afterGroups[unclassifiedFamily]; ok {
		names = append(names, unclassifiedFamily)
	}

	out := make([]FamilyComparison, 0, len(names))
	for _, name := range names {
		out = append(out, compareFamily(name, beforeGroups[name], afterGroups[name]))
	}

	// Bonferroni: m is the number of families with an interval; the adjusted level is 1 - 0.05/m.
	fm := 0
	for _, fc := range out {
		if fc.IntervalAvailable {
			fm++
		}
	}
	for i := range out {
		if out[i].IntervalAvailable && fm > 0 && len(out[i].draws) > 0 {
			alpha := 0.05 / float64(fm)
			out[i].AdjLow = percentile(out[i].draws, alpha/2)
			out[i].AdjHigh = percentile(out[i].draws, 1-alpha/2)
			out[i].AdjIntervalAvailable = true
			out[i].Verdict = familyVerdict(out[i].Difference, out[i].Low, out[i].High, out[i].AdjLow, out[i].AdjHigh)
		}
	}
	return out
}

// familyPair is one case paired across both arms within a family, with all runs summed.
type familyPair struct {
	beforeCaught, beforeDefects int
	afterCaught, afterDefects   int
}

// compareFamily compares one family between two readings.
func compareFamily(name string, rb, ra map[string][]Result) FamilyComparison {
	fc := FamilyComparison{Name: name}

	// Pair cases where both arms have valid runs in this family. The case names are sorted
	// before the resampling draws by index: a map's iteration order is randomized, and with a
	// fixed seed the printed bounds must not depend on it.
	var cases []familyPair
	names := make([]string, 0, len(rb))
	for caseName := range rb {
		names = append(names, caseName)
	}
	slices.Sort(names)
	for _, caseName := range names {
		runsB := rb[caseName]
		runsA, ok := ra[caseName]
		if !ok {
			continue
		}
		if !runsValid(runsB) || !runsValid(runsA) {
			continue
		}
		var cb, db, ca, da int
		for _, r := range runsB {
			cb += r.Caught
			db += r.Total
		}
		for _, r := range runsA {
			ca += r.Caught
			da += r.Total
		}
		if db == 0 || da == 0 {
			continue
		}
		cases = append(cases, familyPair{beforeCaught: cb, beforeDefects: db, afterCaught: ca, afterDefects: da})
		fc.Cases++
		fc.DefectsBefore += db
		fc.DefectsAfter += da
		fc.CaughtBefore += cb
		fc.CaughtAfter += ca
	}

	if fc.Cases == 0 {
		fc.Verdict = "too few cases"
		return fc
	}

	beforeRate := float64(fc.CaughtBefore) / float64(fc.DefectsBefore)
	afterRate := float64(fc.CaughtAfter) / float64(fc.DefectsAfter)
	fc.Difference = afterRate - beforeRate

	if fc.Cases < familyMinPairedCases {
		fc.Verdict = "too few cases"
		return fc
	}

	// Bootstrap: paired resampling of cases within the family.
	rng := rand.New(rand.NewSource(familyBootstrapSeed))
	draws := make([]float64, 0, familyBootstrapResamples)
	for i := 0; i < familyBootstrapResamples; i++ {
		var cb, db, ca, da int
		for range cases {
			c := cases[rng.Intn(len(cases))]
			cb += c.beforeCaught
			db += c.beforeDefects
			ca += c.afterCaught
			da += c.afterDefects
		}
		if db == 0 || da == 0 {
			continue
		}
		draws = append(draws, float64(ca)/float64(da)-float64(cb)/float64(db))
	}
	if len(draws) == 0 {
		fc.Verdict = "interval unavailable"
		return fc
	}
	slices.Sort(draws)
	fc.draws = draws
	fc.IntervalAvailable = true
	fc.Low = percentile(draws, 0.025)
	fc.High = percentile(draws, 0.975)
	fc.Verdict = "within noise" // refined in the Bonferroni pass
	return fc
}

// familyVerdict applies the same rule as the metric engine: the adjusted interval decides
// better/worse/changed; "unclear" when only the 95% interval excludes zero.
func familyVerdict(difference, low95, high95, lowAdj, highAdj float64) string {
	if lowAdj > 0 || highAdj < 0 {
		// Families are about caught rate: higher is better.
		if lowAdj > 0 {
			return "better"
		}
		return "worse"
	}
	if low95 > 0 || high95 < 0 {
		return "unclear"
	}
	return "within noise"
}

// caseFamily is the family a case's runs declare: the first non-empty one, the same rule
// groupByFamily uses.
func caseFamily(runs []Result) string {
	for _, r := range runs {
		if r.Family != "" {
			return r.Family
		}
	}
	return ""
}

// familyMismatches counts the cases present in both readings whose declared family differs
// between them: one arm may predate families, or a key may have changed. Such a case cannot be
// paired in either family group, so the split leaves it out; the Families section says how many
// rather than showing rows of zeros.
func familyMismatches(before, after Aggregate) int {
	byBefore, byAfter := runsByCase(before.Cases), runsByCase(after.Cases)
	n := 0
	for name, rb := range byBefore {
		ra, ok := byAfter[name]
		if !ok {
			continue
		}
		if caseFamily(rb) != caseFamily(ra) {
			n++
		}
	}
	return n
}

// groupByFamily groups case runs by their declared family, using the unclassified bucket for
// cases that predate families. Controls have no keyed defect and stay out of the split, matching
// familyTotals in reading.go: grouping them would publish an "unclassified" row that only
// control runs filled, with zero paired cases.
func groupByFamily(byCase map[string][]Result) map[string]map[string][]Result {
	groups := map[string]map[string][]Result{}
	for name, runs := range byCase {
		if hasControl(runs) {
			continue
		}
		family := caseFamily(runs)
		if family == "" {
			family = unclassifiedFamily
		}
		if groups[family] == nil {
			groups[family] = map[string][]Result{}
		}
		groups[family][name] = runs
	}
	return groups
}

// compareMovers finds the 10 cases whose caught rate moved most between the two readings, up or
// down. Ties are broken by case name. A single case moving is not evidence of a trend.
func compareMovers(before, after Aggregate) []CaseMover {
	byBefore, byAfter := runsByCase(before.Cases), runsByCase(after.Cases)
	var movers []CaseMover
	for name, rb := range byBefore {
		ra, ok := byAfter[name]
		if !ok {
			continue
		}
		if !runsValid(rb) || !runsValid(ra) {
			continue
		}
		var cb, db, ca, da int
		family := ""
		for _, r := range rb {
			cb += r.Caught
			db += r.Total
			if r.Family != "" {
				family = r.Family
			}
		}
		for _, r := range ra {
			ca += r.Caught
			da += r.Total
			if r.Family != "" {
				family = r.Family
			}
		}
		if db == 0 || da == 0 {
			continue
		}
		rateB := float64(cb) / float64(db)
		rateA := float64(ca) / float64(da)
		change := rateA - rateB
		if change == 0 {
			continue
		}
		movers = append(movers, CaseMover{
			Case: name, Family: family,
			CaughtBefore: cb, TotalBefore: db,
			CaughtAfter: ca, TotalAfter: da,
			RateBefore: rateB, RateAfter: rateA,
			Change: change,
		})
	}
	// Sort by absolute change descending, then by case name for ties.
	slices.SortFunc(movers, func(a, b CaseMover) int {
		absA, absB := a.Change, b.Change
		if absA < 0 {
			absA = -absA
		}
		if absB < 0 {
			absB = -absB
		}
		if absA != absB {
			if absA > absB {
				return -1
			}
			return 1
		}
		if a.Case < b.Case {
			return -1
		}
		if a.Case > b.Case {
			return 1
		}
		return 0
	})
	if len(movers) > 10 {
		movers = movers[:10]
	}
	return movers
}

// compareSkillFiles compares which skill files each arm's runs opened, per file, as the share of
// recorded runs that opened it.
func compareSkillFiles(before, after Aggregate) SkillFilesComparison {
	sfc := SkillFilesComparison{}

	beforeRecorded, beforeCounts := tallySkillReads(before.Cases)
	afterRecorded, afterCounts := tallySkillReads(after.Cases)
	sfc.RecordedBefore = beforeRecorded
	sfc.RecordedAfter = afterRecorded

	if beforeRecorded == 0 || afterRecorded == 0 {
		if beforeRecorded == 0 && afterRecorded == 0 {
			sfc.NotRecorded = "neither arm recorded skill reads"
		} else if beforeRecorded == 0 {
			sfc.NotRecorded = "the before arm recorded no skill reads"
		} else {
			sfc.NotRecorded = "the after arm recorded no skill reads"
		}
		return sfc
	}

	// Collect all file paths from both arms.
	allPaths := map[string]bool{}
	for p := range beforeCounts {
		allPaths[p] = true
	}
	for p := range afterCounts {
		allPaths[p] = true
	}

	for p := range allPaths {
		bc, ac := beforeCounts[p], afterCounts[p]
		if bc == 0 && ac == 0 {
			continue
		}
		sfc.Files = append(sfc.Files, SkillFileShare{
			Path:        p,
			BeforeShare: float64(bc) / float64(beforeRecorded),
			AfterShare:  float64(ac) / float64(afterRecorded),
			BeforeCount: bc,
			AfterCount:  ac,
		})
		if bc > 0 && ac == 0 {
			sfc.OnlyBefore = append(sfc.OnlyBefore, p)
		}
		if ac > 0 && bc == 0 {
			sfc.OnlyAfter = append(sfc.OnlyAfter, p)
		}
	}
	slices.SortFunc(sfc.Files, func(a, b SkillFileShare) int {
		if a.Path < b.Path {
			return -1
		}
		if a.Path > b.Path {
			return 1
		}
		return 0
	})
	slices.Sort(sfc.OnlyBefore)
	slices.Sort(sfc.OnlyAfter)

	// When the skill content differs between arms, check whether the aggregates say which files changed.
	bp := aggregateProvenance(before)
	ap := aggregateProvenance(after)
	if bp.SkillsDigest != "" && ap.SkillsDigest != "" && bp.SkillsDigest != ap.SkillsDigest {
		sfc.SkillsDiffer = true
		// The aggregates carry a skills_digest but no list of changed files, so we cannot name
		// a changed file no run opened without guessing.
		sfc.ChangedFilesUnknown = true
	}
	return sfc
}

// familiesMarkdown renders the Families section.
func (c Comparison) familiesMarkdown() string {
	if len(c.Families) == 0 {
		return ""
	}
	var w strings.Builder
	w.WriteString("## Families\n\n")
	w.WriteString("Families are exploratory: a family is a slice of the corpus, not an independent experiment.\n\n")
	w.WriteString("| family | cases | defects | caught before | caught after | diff | 95% interval | adj. interval | verdict |\n")
	w.WriteString("|---|---|---|---|---|---|---|---|---|\n")
	fm := 0
	for _, f := range c.Families {
		if f.IntervalAvailable {
			fm++
		}
	}
	for _, f := range c.Families {
		defects := fmt.Sprintf("%d", f.DefectsBefore)
		if f.DefectsAfter != f.DefectsBefore {
			defects = fmt.Sprintf("%d → %d", f.DefectsBefore, f.DefectsAfter)
		}
		interval, adjInterval := "-", "-"
		if f.IntervalAvailable {
			interval = fmt.Sprintf("[%+.3f, %+.3f]", f.Low, f.High)
		}
		if f.AdjIntervalAvailable {
			adjInterval = fmt.Sprintf("[%+.3f, %+.3f]", f.AdjLow, f.AdjHigh)
		}
		fmt.Fprintf(&w, "| %s | %d | %s | %d/%d | %d/%d | %+.3f | %s | %s | %s |\n",
			mdCell(f.Name), f.Cases, defects, f.CaughtBefore, f.DefectsBefore, f.CaughtAfter, f.DefectsAfter,
			f.Difference, interval, adjInterval, f.Verdict)
	}
	if fm > 0 {
		adjLevel := 1 - 0.05/float64(fm)
		fmt.Fprintf(&w, "\nAdjusted interval level %.4f (Bonferroni over %d families with an interval). ", adjLevel, fm)
	}
	if n := familyMismatches(c.Before, c.After); n > 0 {
		fmt.Fprintf(&w, "\nThe family split leaves out %d case%s whose family differs between the two readings. ", n, plural(n))
	}
	w.WriteString("A family with under 5 paired cases reads \"too few cases\" with counts shown and no interval.\n")
	return w.String()
}

// moversMarkdown renders the Most-moved cases section.
func (c Comparison) moversMarkdown() string {
	var w strings.Builder
	w.WriteString("## Most-moved cases\n\n")
	if len(c.Movers) == 0 {
		w.WriteString("none moved\n")
	} else {
		w.WriteString("The 10 cases whose caught rate moved most, up or down. A single case moving is not evidence.\n\n")
		w.WriteString("| case | family | caught before | caught after | rate before | rate after | change |\n")
		w.WriteString("|---|---|---|---|---|---|---|\n")
		for _, m := range c.Movers {
			family := m.Family
			if family == "" {
				family = unclassifiedFamily
			}
			fmt.Fprintf(&w, "| %s | %s | %d/%d | %d/%d | %.3f | %.3f | %+.3f |\n",
				mdCell(m.Case), mdCell(family), m.CaughtBefore, m.TotalBefore, m.CaughtAfter, m.TotalAfter,
				m.RateBefore, m.RateAfter, m.Change)
		}
	}
	w.WriteString("\nA single case moving is not evidence of a trend.\n")
	return w.String()
}

// skillFilesMarkdown renders the Skill files read section.
func (c Comparison) skillFilesMarkdown() string {
	var w strings.Builder
	w.WriteString("## Skill files read\n\n")
	sfc := c.SkillFiles
	if sfc.NotRecorded != "" {
		fmt.Fprintf(&w, "not recorded: %s.\n", sfc.NotRecorded)
		return w.String()
	}
	if len(sfc.Files) == 0 {
		w.WriteString("none opened\n")
		return w.String()
	}
	w.WriteString(fmt.Sprintf("Share of recorded runs that opened each file (before: %d runs, after: %d runs).\n\n",
		sfc.RecordedBefore, sfc.RecordedAfter))
	w.WriteString("| file | before share | after share | before runs | after runs |\n")
	w.WriteString("|---|---|---|---|---|\n")
	for _, f := range sfc.Files {
		fmt.Fprintf(&w, "| %s | %.3f | %.3f | %d | %d |\n",
			mdCell(f.Path), f.BeforeShare, f.AfterShare, f.BeforeCount, f.AfterCount)
	}
	if len(sfc.OnlyBefore) > 0 {
		fmt.Fprintf(&w, "\nOpened only in the before arm: %s.\n", strings.Join(sfc.OnlyBefore, ", "))
	}
	if len(sfc.OnlyAfter) > 0 {
		fmt.Fprintf(&w, "Opened only in the after arm: %s.\n", strings.Join(sfc.OnlyAfter, ", "))
	}
	if sfc.SkillsDiffer {
		if sfc.ChangedFilesUnknown {
			w.WriteString("\nThe skill content differs between arms (different skills digest), but the aggregates do not say which files changed; no changed file is named rather than guessed.\n")
		}
	}
	return w.String()
}
