package bench

import (
	"fmt"
	"math"
	"math/rand"
	"slices"
	"strconv"
	"strings"
)

const planlessNote = "note: - means plan-only metrics are unavailable when no plan was recorded; caught remains meaningful."

// RenderHistory masks plan-only cells for plan-less readings without changing stored rows.
func RenderHistory(text string) string {
	lines := strings.Split(text, "\n")
	var headers []string
	masked := false
	for i, line := range lines {
		if !strings.HasPrefix(line, "|") {
			continue
		}
		cells := strings.Split(line, "|")
		if strings.Contains(line, "| cases |") {
			headers = cells
			continue
		}
		if len(cells) != len(headers) {
			continue
		}
		values := map[string]int{}
		for j, h := range headers {
			if name := strings.TrimSpace(h); (name == "no plan" || name == "no_plan") && strings.TrimSpace(cells[j]) == "-" {
				masked = true // stored already masked by AppendHistory
			}
			n, _ := strconv.Atoi(strings.TrimSpace(cells[j]))
			values[strings.TrimSpace(h)] = n
		}
		noPlan := values["no plan"] + values["no_plan"]
		runs := values["runs"]
		if runs < 1 {
			runs = 1
		}
		if noPlan == 0 || noPlan+values["failed"]+values["invalid"] != values["cases"]*runs {
			continue
		}
		for j, h := range headers {
			switch strings.TrimSpace(h) {
			case "reported", "found", "recall", "false positives", "false_positives", "no plan", "no_plan", "light", "micro", "unique found", "unique confirmed", "unique_found", "unique_confirmed", "precision", "pending", "out of scope":
				cells[j] = " - "
			}
		}
		lines[i] = strings.Join(cells, "|")
		masked = true
	}
	result := strings.Join(lines, "\n")
	if masked && !strings.Contains(result, planlessNote) {
		result = strings.TrimRight(result, "\n") + "\n" + planlessNote + "\n"
	}
	return result
}

func hasPlans(a Aggregate) bool {
	for _, r := range a.Cases {
		if r.PlanFound || r.Found > 0 || r.FindingRows > 0 {
			return true
		}
	}
	return len(a.Cases) == 0 // legacy aggregates without case observations are unknown
}

// CaughtDifference bounds the caught difference by resampling cases, not defect-runs.
//
// The case is the cluster: every run of one case, and every defect inside it, measures the same
// ground, so a second run widens the denominator without adding an independent observation — the
// same count Aggregate.Caught warns about. Resampling cases with all their runs keeps the interval
// width a property of how many cases the corpus draws from, which is the question a comparison
// between two arms asks. A bound over defect-runs answered a narrower question and got narrower as
// --runs rose, turning repetition into significance.
func (c Comparison) CaughtDifference() string {
	if len(c.Before.Cases) == 0 || len(c.After.Cases) == 0 {
		return "caught difference: unavailable (no per-case observations to cluster)."
	}
	clusters := clusterCases(c.Before, c.After)
	if len(clusters.cases) == 0 || clusters.before.defects == 0 || clusters.after.defects == 0 {
		msg := "caught difference: unavailable (no defect-run denominator"
		if clusters.excluded > 0 {
			msg += fmt.Sprintf("; %d case%s excluded", clusters.excluded, plural(clusters.excluded))
		}
		return msg + ")."
	}
	if len(clusters.cases) < caughtMinCases {
		return fmt.Sprintf("caught difference: unavailable (a case-clustered interval needs at least %d cases; %d scored, %d excluded).", caughtMinCases, len(clusters.cases), clusters.excluded)
	}
	low, high := clusters.bounds()
	verdict := "outside noise"
	if low <= 0 && high >= 0 {
		verdict = "within noise"
	}
	msg := fmt.Sprintf("caught difference %d/%d vs %d/%d is %s (95%% case-clustered bootstrap interval: %+.3f to %+.3f over %d case%s",
		clusters.before.caught, clusters.before.defects, clusters.after.caught, clusters.after.defects, verdict, low, high, len(clusters.cases), plural(len(clusters.cases)))
	if clusters.excluded > 0 {
		msg += fmt.Sprintf("; %d excluded", clusters.excluded)
	}
	return msg + ")."
}

// caughtTally is one reading's caught over defects, summed the way the reading sums them.
type caughtTally struct{ caught, defects int }

// caughtCluster is one case the two readings both scored, with all of its runs.
type caughtCluster struct{ before, after caughtTally }

// caughtClusters is a comparison reduced to its unit. excluded counts the cases the comparison could
// not use — one reading could not score it, it is absent from one side, or it carries no defect-run
// on either side — so a verdict names them instead of silently widening the denominator.
type caughtClusters struct {
	cases    []caughtCluster
	excluded int
	before   caughtTally
	after    caughtTally
}

// clusterCases pairs the readings by case name. Every run of a case belongs to that case's cluster:
// a reading with three runs stores three results for it, and dropping all but the last would make the
// estimate depend on which run happened to be scored last. A control, a case with no defect-run on
// either side, and a case the two readings did not score the same number of times stay out; only the
// last two are counted as excluded, because a control was never in the denominator to begin with.
func clusterCases(before, after Aggregate) caughtClusters {
	byBefore, byAfter := runsByCase(before.Cases), runsByCase(after.Cases)
	var clusters caughtClusters
	for _, name := range unionCaseNames(byBefore, byAfter) {
		pair, counted, ok := pairCluster(byBefore[name], byAfter[name])
		if !counted {
			continue
		}
		if !ok {
			clusters.excluded++
			continue
		}
		clusters.add(pair)
	}
	return clusters
}

// pairCluster decides what one case contributes to the comparison. counted is false when the case
// was never in the denominator (a control); a counted case that is not ok is one the comparison
// must name in the verdict instead of silently widening it.
func pairCluster(rb, ra []Result) (pair caughtCluster, counted, ok bool) {
	if hasControl(rb) || hasControl(ra) {
		return caughtCluster{}, false, false
	}
	if len(rb) == 0 || len(rb) != len(ra) {
		return caughtCluster{}, true, false
	}
	before, okBefore := tallyRuns(rb)
	after, okAfter := tallyRuns(ra)
	if !okBefore || !okAfter || before.defects == 0 || after.defects == 0 {
		return caughtCluster{}, true, false
	}
	return caughtCluster{before: before, after: after}, true, true
}

// add keeps the verdict's totals equal to the clusters it was computed over, never to the
// aggregates it came from.
func (cc *caughtClusters) add(pair caughtCluster) {
	cc.cases = append(cc.cases, pair)
	cc.before.caught += pair.before.caught
	cc.before.defects += pair.before.defects
	cc.after.caught += pair.after.caught
	cc.after.defects += pair.after.defects
}

func unionCaseNames(before, after map[string][]Result) []string {
	names := make([]string, 0, len(before)+len(after))
	for name := range before {
		names = append(names, name)
	}
	for name := range after {
		if _, ok := before[name]; !ok {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

func runsByCase(results []Result) map[string][]Result {
	byCase := map[string][]Result{}
	for _, r := range results {
		byCase[r.Case] = append(byCase[r.Case], r)
	}
	return byCase
}

func hasControl(results []Result) bool {
	for _, r := range results {
		if r.Control {
			return true
		}
	}
	return false
}

// tallyRuns sums a case's runs the way the reading sums them: every valid run adds its defects to the
// denominator and its catches to the numerator. A failed or invalid run makes the case unscoreable,
// never silently lighter.
func tallyRuns(results []Result) (caughtTally, bool) {
	var tally caughtTally
	if len(results) == 0 {
		return tally, false
	}
	for _, r := range results {
		if r.Failed || r.Invalid {
			return caughtTally{}, false
		}
		tally.caught += r.Caught
		tally.defects += r.Total
	}
	return tally, true
}

const (
	// caughtBootstrapResamples and caughtBootstrapSeed are fixed so a published interval is
	// reproducible: the same readings print the same bounds on every run and every machine.
	caughtBootstrapResamples = 10000
	caughtBootstrapSeed      = 510
	// caughtMinCases is the floor below which the bootstrap has nothing to resample: with one
	// cluster every replicate is that same case, so the interval collapses onto the point estimate
	// and would report a certainty the reading never measured.
	caughtMinCases = 2
)

// bounds is the 95% percentile interval of the caught difference over resampled cases. Both arms
// draw the same case in a replicate, so a difference between the arms is what varies, never which
// case was drawn.
func (cc caughtClusters) bounds() (float64, float64) {
	return cc.boundsAt(0.95)
}

// boundsAt is the percentile interval of the caught difference at the given confidence level.
// Both arms draw the same case in a replicate, so a difference between the arms is what varies,
// never which case was drawn. The staged comparison uses this at 99% for the first look and 96%
// for the final look.
func (cc caughtClusters) boundsAt(level float64) (float64, float64) {
	rng := rand.New(rand.NewSource(caughtBootstrapSeed))
	draws := make([]float64, caughtBootstrapResamples)
	for i := range draws {
		var cb, db, ca, da int
		for range cc.cases {
			cl := cc.cases[rng.Intn(len(cc.cases))]
			cb += cl.before.caught
			db += cl.before.defects
			ca += cl.after.caught
			da += cl.after.defects
		}
		draws[i] = float64(ca)/float64(da) - float64(cb)/float64(db)
	}
	slices.Sort(draws)
	alpha := (1 - level) / 2
	return percentile(draws, alpha), percentile(draws, 1-alpha)
}

func percentile(sorted []float64, p float64) float64 {
	i := int(p * float64(len(sorted)-1))
	if i < 0 {
		i = 0
	}
	if i >= len(sorted) {
		i = len(sorted) - 1
	}
	return sorted[i]
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// unclassifiedFamily buckets the case-runs whose key predates families. They are counted, never
// dropped: a reading that silently lost them would report a better recall than the corpus supports.
const unclassifiedFamily = "unclassified"

// familyTotal is one failure kind's caught over defects across a reading's valid case-runs.
type familyTotal struct {
	Name    string
	Caught  int
	Defects int
}

// familyTotals splits a reading by the failure kind its cases declare, in the order Families lists them
// and with unclassified last. Controls have no keyed defect and invalid or failed runs are already out
// of recall's denominator, so all three stay out of the split.
func familyTotals(a Aggregate) []familyTotal {
	counts := map[string]*familyTotal{}
	for _, r := range a.Cases {
		if r.Control || r.Invalid || r.Failed {
			continue
		}
		name := r.Family
		if name == "" {
			name = unclassifiedFamily
		}
		c := counts[name]
		if c == nil {
			c = &familyTotal{Name: name}
			counts[name] = c
		}
		c.Caught += r.Caught
		c.Defects += r.Total
	}
	totals := make([]familyTotal, 0, len(counts))
	for _, name := range Families {
		if c := counts[name]; c != nil {
			totals = append(totals, *c)
			delete(counts, name)
		}
	}
	// A name outside Families (an older or hand-edited key) is still published rather than lost.
	leftover := make([]string, 0, len(counts))
	for name := range counts {
		if name != unclassifiedFamily {
			leftover = append(leftover, name)
		}
	}
	slices.Sort(leftover)
	for _, name := range leftover {
		totals = append(totals, *counts[name])
	}
	if c := counts[unclassifiedFamily]; c != nil {
		totals = append(totals, *c)
	}
	return totals
}

// Prior is what the target repository has already been bitten by, handed in by the caller. The bench holds no path
// and reads no file: what the corpus covers is the bench's, what the target pays for is the target's.
type Prior struct {
	Name  string
	Count int
}

// familySection publishes which failure kinds a reading caught and which it missed, so the next run can
// be aimed at the weakest family instead of the whole corpus. When the caller passed the target's own memory, it
// also says how often each family already bit this repository, so coverage and cost are read together.
func familySection(a Aggregate) string {
	totals := familyTotals(a)
	if len(totals) == 0 {
		return ""
	}
	parts := make([]string, 0, len(totals))
	for _, t := range totals {
		parts = append(parts, fmt.Sprintf("%s %d/%d", t.Name, t.Caught, t.Defects))
	}
	section := "\ncaught by family: " + strings.Join(parts, " · ") + "\n"
	if len(a.Prior) > 0 {
		bitten := make([]string, 0, len(a.Prior))
		for _, p := range a.Prior {
			bitten = append(bitten, fmt.Sprintf("%s %d", p.Name, p.Count))
		}
		section += "already bitten here: " + strings.Join(bitten, " · ") + "\n"
	}
	return section
}

// familiesTotals names the failure kinds a reading was aimed at, so a summary of a family-scoped run is never
// mistaken for a reading over the whole corpus. Empty when the run selected every case.
func familiesTotals(a Aggregate) string {
	if len(a.Families) == 0 {
		return ""
	}
	return " · families: " + strings.Join(a.Families, ", ")
}

// The readiness index is the one number a reading puts on a scale of 0 to 100, so a reader can compare two
// readings without holding five numbers in their head. Its parts are published beside it and never hidden, and it
// is a convention, not a measurement: recall says how much of the planted breakage the reading proved, breadth
// says whether it proved it across the kinds the corpus carries, and precision says whether it invented defects on
// clean code. Cost is deliberately absent — folding dollars in needs a reference price, which is a product
// decision, not a property of one reading — so it stays a separate published number.
const (
	indexRecallWeight    = 0.5
	indexBreadthWeight   = 0.3
	indexPrecisionWeight = 0.2
)

// Index is the score of one reading plus the parts that produced it, so nobody has to take the number on faith.
// Scored is false when the reading had no defect-runs: a zero there would read as a total failure instead of a
// missing measurement.
type Index struct {
	Score     float64
	Recall    float64
	Breadth   float64
	Precision float64
	Controls  int // control case-runs the precision was measured over; 0 means it was not measured
	Scored    bool
}

// indexOf scores one reading. When no control case ran, precision is excluded and the remaining weights
// renormalize: a reading is never credited with a measurement it did not make.
func indexOf(a Aggregate) Index {
	// Every number comes from the same per-family split the summary prints, so a reading's score can never
	// disagree with the rows beneath it, and an Aggregate built without the run's tallies still scores.
	totals := familyTotals(a)
	defects, caught, kinds, covered := 0, 0, 0, 0
	for _, t := range totals {
		defects += t.Defects
		caught += t.Caught
		if t.Defects == 0 {
			continue
		}
		kinds++
		if t.Caught > 0 {
			covered++
		}
	}
	if defects == 0 {
		return Index{}
	}
	recall := float64(caught) / float64(defects)
	breadth := 0.0
	if kinds > 0 {
		breadth = float64(covered) / float64(kinds)
	}
	score := indexRecallWeight*recall + indexBreadthWeight*breadth
	weight := indexRecallWeight + indexBreadthWeight
	precision, controls := 1.0, 0
	if runs, inventions := controlTotals(a); runs > 0 {
		controls = runs
		precision = 1 - float64(inventions)/float64(runs)
		if precision < 0 {
			precision = 0
		}
		score += indexPrecisionWeight * precision
		weight += indexPrecisionWeight
	}
	return Index{Score: math.Round(100 * score / weight), Recall: recall, Breadth: breadth, Precision: precision, Controls: controls, Scored: true}
}

// indexSection publishes the score with its parts, and names the part that was not measured instead of scoring it.
func indexSection(a Aggregate) string {
	index := indexOf(a)
	if !index.Scored {
		return ""
	}
	parts := fmt.Sprintf("recall %.2f · breadth %.2f", index.Recall, index.Breadth)
	if index.Controls > 0 {
		parts += fmt.Sprintf(" · precision %.2f over %d control runs", index.Precision, index.Controls)
	} else {
		parts += " · precision not measured: no control case ran"
	}
	return fmt.Sprintf("\nindex: %d/100 (%s)\n", int(index.Score), parts)
}

func planlessSummary(a Aggregate) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Bench %s\n\nModel: %s · case-runs: %d · %s%s%s", a.TS, a.Model, len(a.Cases), planlessTotals(a), roundsTotals(a)+sessionsTotals(a), familiesTotals(a))
	if a.Corpus != "" {
		fmt.Fprintf(&b, " · corpus: %s", a.Corpus)
	}
	if a.DryRun {
		b.WriteString(" · dry-run")
	}
	if a.CostCeilingHit {
		b.WriteString(" · cost ceiling hit")
	}
	fmt.Fprintf(&b, "\n%s\n\n", planlessNote)
	b.WriteString("| case | reported | pinned | caught | light | micro | false positives | cost USD | turns | minutes | note | precision (pending) |\n|---|---|---|---|---|---|---|---|---|---|---|---|\n")
	for _, r := range a.Cases {
		if r.Control {
			cell := controlCell(r.ControlInventions, r.PlanFound)
			fmt.Fprintf(&b, "| %s | %s | %s | %s | - | - | - | %.3f | %d | %.1f | %s | - |\n", r.Case, cell, cell, cell, r.CostUSD, r.Turns, r.Seconds/60, strings.TrimSpace(noPlanTag(r)))
			continue
		}
		note := noteText(r)
		fmt.Fprintf(&b, "| %s | - | - | %s | - | - | - | %.3f | %d | %.1f | %s | - |\n", r.Case, cell(r, r.Caught), r.CostUSD, r.Turns, r.Seconds/60, note)
	}
	b.WriteString(familySection(a))
	b.WriteString(indexSection(a))
	b.WriteString(missSection(a))
	b.WriteString(routerSection(a))
	b.WriteString(skillReadsSection(a))
	return b.String()
}

// controlRuns and controlInventions name the two numbers a control arm publishes.
func controlRuns(a Aggregate) int {
	runs, _ := controlTotals(a)
	return runs
}

func controlInventions(a Aggregate) int {
	_, inventions := controlTotals(a)
	return inventions
}

// controlTotals derives the control counts from the cases the summary is about to print, so the
// header can never claim a number the rows below it contradict.
func controlTotals(a Aggregate) (runs, inventions int) {
	for _, r := range a.Cases {
		if !r.Control {
			continue
		}
		runs++
		inventions += r.ControlInventions
	}
	return runs, inventions
}

func planlessTotals(a Aggregate) string {
	line := fmt.Sprintf("caught (defect-runs): %d/%d · caught (unique defects): %d/%d · failed: %d runs · invalid: %d runs · controls: %d runs · inventions on controls: %d finding rows · cost (USD): $%.3f", a.Caught, a.Defects, a.UniqueCaught, a.UniqueDefects, a.Failed, a.Invalid, controlRuns(a), controlInventions(a), a.CostUSD)
	if a.SupersededCostUSD > 0 {
		line += fmt.Sprintf(" · superseded cost (USD): $%.3f", a.SupersededCostUSD)
	}
	return line
}
