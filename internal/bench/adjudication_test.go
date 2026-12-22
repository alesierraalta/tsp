package bench

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFalsePositiveRequiresAdjudication(t *testing.T) {
	key := Key{ID: "case-95", Defects: []Defect{{ID: "D1", File: "src/render.js", Line: 12, Keywords: []string{"escape"}}}}
	finding := "| F1 | src/other.js:3 unrelated finding | M | yes | | open | me | - | - |\n"
	p := plan(finding, "")

	r := Score(p, key)
	if r.FalsePositives != 0 || r.PendingAdjudication != 1 || r.Precision != nil {
		t.Fatalf("mechanical score = %+v, want no false positive, one pending row, and undefined precision", r)
	}

	adj := adjudicationFor(t, p, key, 1, VerdictFalsePositive, "")
	r, err := ScoreAdjudicated(p, key, &adj)
	if err != nil {
		t.Fatal(err)
	}
	if r.FalsePositives != 1 || r.AdjudicatedFalse != 1 || r.PendingAdjudication != 0 || !r.AdjudicationComplete {
		t.Fatalf("adjudicated score = %+v, want one adjudicated false positive and no pending rows", r)
	}
	if r.Precision == nil || *r.Precision != 0 {
		t.Fatalf("precision = %v, want 0", r.Precision)
	}
}

func TestProposedMatchesRemainPendingWithoutARecord(t *testing.T) {
	key := Key{ID: "case-95", Defects: []Defect{{ID: "D1", File: "src/render.js", Line: 12, Keywords: []string{"escape"}}}}
	p := plan("| F1 | src/render.js:12 escape | M | yes | E1 | open | me | - | - |\n| F2 | src/other.js:3 unrelated finding | M | yes | E2 | open | me | - | - |\n", "| E1 | c | cmd | i | o | m | r | observed |\n| E2 | c | cmd | i | o | m | r | observed |\n")

	r := Score(p, key)
	if r.Found != 1 || r.UnmatchedFindings != 1 || r.PendingAdjudication != 2 || r.Precision != nil {
		t.Fatalf("score = %+v, want one proposed match, one unmatched row, and two pending rows", r)
	}
}

func TestAdjudicatedDefectCanConfirmAnUnproposedDefect(t *testing.T) {
	key := Key{ID: "case-95", Defects: []Defect{{ID: "D1", File: "src/render.js", Line: 12, Keywords: []string{"escape"}}}}
	p := plan("| F1 | src/other.js:3 unrelated finding | M | yes | | open | me | - | - |\n", "")
	adj := adjudicationFor(t, p, key, 1, VerdictDefect, "D1")

	r, err := ScoreAdjudicated(p, key, &adj)
	if err != nil {
		t.Fatal(err)
	}
	if r.Found != 0 || r.AdjudicatedTrue != 1 || r.Defects[0].Found || !r.Defects[0].Confirmed {
		t.Fatalf("score = %+v, want a confirmed defect without changing mechanical found", r)
	}
}

func TestOutOfScopeDoesNotEnterPrecision(t *testing.T) {
	key := Key{ID: "case-95", Defects: []Defect{{ID: "D1", File: "src/render.js", Line: 12, Keywords: []string{"escape"}}}}
	p := plan("| F1 | docs/style.md:3 wording suggestion | N | yes | | open | me | - | - |\n", "")
	adj := adjudicationFor(t, p, key, 1, VerdictOutOfScope, "")

	r, err := ScoreAdjudicated(p, key, &adj)
	if err != nil {
		t.Fatal(err)
	}
	if r.OutOfScope != 1 || r.FalsePositives != 0 || r.Precision != nil || !r.AdjudicationComplete {
		t.Fatalf("score = %+v, want one out-of-scope row, no false positives, and undefined precision", r)
	}
}

func TestStaleAdjudicationFingerprintIsRefused(t *testing.T) {
	key := Key{ID: "case-95", Defects: []Defect{{ID: "D1", File: "src/render.js", Line: 12, Keywords: []string{"escape"}}}}
	p := plan("| F1 | src/other.js:3 unrelated finding | M | yes | | open | me | - | - |\n", "")
	adj := Adjudication{Case: key.ID, Run: 1, Decisions: []Decision{{
		Row: 1, RowFingerprint: "stale", Verdict: VerdictFalsePositive, By: "reviewer", TS: "2025-01-01T00:00:00Z", Reason: "confirmed",
	}}}

	_, err := ScoreAdjudicated(p, key, &adj)
	if err == nil || !strings.Contains(err.Error(), "row 1") || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("error = %v, want a stale decision error naming row 1", err)
	}
}

func TestAdjudicationRejectsDuplicateUnknownAndMismatchedDecisions(t *testing.T) {
	key := Key{ID: "case-95", Defects: []Defect{{ID: "D1", File: "src/render.js", Line: 12, Keywords: []string{"escape"}}}, Traps: []Trap{{ID: "t1", File: "src/render.js", Line: 20, Keywords: []string{"jitter"}, Documented: "README.md:9"}}}
	p := plan("| F1 | src/other.js:3 unrelated finding | M | yes | | open | me | - | - |\n", "")
	fp := findingFingerprint(t, p, 1)

	tests := []struct {
		name string
		adj  Adjudication
		want string
	}{
		{
			name: "duplicate row",
			adj: Adjudication{Case: key.ID, Run: 1, Decisions: []Decision{
				decision(1, fp, VerdictFalsePositive, "", "first"),
				decision(1, fp, VerdictOutOfScope, "", "second"),
			}},
			want: "row 1",
		},
		{
			name: "unknown verdict",
			adj:  Adjudication{Case: key.ID, Run: 1, Decisions: []Decision{decision(1, fp, "unknown", "", "reason")}},
			want: "unknown",
		},
		{
			name: "unknown defect id",
			adj:  Adjudication{Case: key.ID, Run: 1, Decisions: []Decision{decision(1, fp, VerdictDefect, "D9", "reason")}},
			want: "D9",
		},
		{
			name: "trap id is never confirmable as a defect",
			adj:  Adjudication{Case: key.ID, Run: 1, Decisions: []Decision{decision(1, fp, VerdictDefect, "t1", "reason")}},
			want: "trap",
		},
		{
			name: "wrong case",
			adj:  Adjudication{Case: "other-case", Run: 1, Decisions: []Decision{decision(1, fp, VerdictFalsePositive, "", "reason")}},
			want: "other-case",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ScoreAdjudicated(p, key, &tt.adj)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestAdjudicationValidationReportsEveryProblem(t *testing.T) {
	adj := Adjudication{
		Case: " ", Run: 0, Decisions: []Decision{
			{Row: 0, RowFingerprint: "", Verdict: "mystery", Defect: "D1", By: "", Reason: ""},
			{Row: 1, RowFingerprint: "fp", Verdict: VerdictFalsePositive, Defect: "D1", By: "reviewer", Reason: "reason"},
			{Row: 1, RowFingerprint: "fp", Verdict: VerdictFalsePositive, By: "reviewer", Reason: "reason"},
		},
	}

	err := adj.Validate()
	if err == nil {
		t.Fatal("Validate() succeeded for an invalid adjudication")
	}
	for _, want := range []string{"case", "run", "row 0", "mystery", "defect", "by", "reason", "row_fingerprint", "row 1"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("validation error = %q, want it to contain %q", err, want)
		}
	}
}

func TestUndefinedPrecisionRoundTripsAsJSONNull(t *testing.T) {
	key := Key{ID: "case-95", Defects: []Defect{{ID: "D1", File: "src/render.js", Line: 12, Keywords: []string{"escape"}}}}
	r := Score(plan("| F1 | docs/style.md:3 wording suggestion | N | yes | | open | me | - | - |\n", ""), key)
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte(`"precision":null`)) {
		t.Fatalf("json = %s, want precision null", raw)
	}
	var decoded Result
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Precision != nil {
		t.Fatalf("decoded precision = %v, want nil", decoded.Precision)
	}
}

func adjudicationFor(t *testing.T, planText string, key Key, row int, verdict, defect string) Adjudication {
	t.Helper()
	return Adjudication{Case: key.ID, Run: 1, Decisions: []Decision{decision(row, findingFingerprint(t, planText, row), verdict, defect, "reviewed")}}
}

func findingFingerprint(t *testing.T, planText string, row int) string {
	t.Helper()
	fingerprint, err := FindingRowFingerprint(planText, row)
	if err != nil {
		t.Fatal(err)
	}
	return fingerprint
}

func decision(row int, fingerprint, verdict, defect, reason string) Decision {
	return Decision{Row: row, RowFingerprint: fingerprint, Verdict: verdict, Defect: defect, By: "reviewer", TS: "2025-01-01T00:00:00Z", Reason: reason}
}

// A record is read from the path the caller names, never discovered: the plan a workspace holds sits
// in the area the evaluated subject writes, so a record found beside it would let the subject rule on
// its own findings. A missing file is an error here because the caller asked for it by name.
func TestLoadAdjudicationRefusesAMissingOrMalformedRecord(t *testing.T) {
	dir := t.TempDir()
	if _, err := LoadAdjudication(filepath.Join(dir, AdjudicationFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing record error = %v, want it to say the file is not there", err)
	}
	sidecar := filepath.Join(dir, AdjudicationFile)
	if err := os.WriteFile(sidecar, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadAdjudication(sidecar); err == nil {
		t.Fatal("a malformed record was accepted")
	}
	record := Adjudication{Case: "c1", Run: 1, Decisions: []Decision{decision(1, "fp", VerdictFalsePositive, "", "reason")}}
	if err := writeJSON(sidecar, record); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadAdjudication(sidecar)
	if err != nil || loaded.Case != "c1" || len(loaded.Decisions) != 1 {
		t.Fatalf("loaded = %+v, %v", loaded, err)
	}
}

// A decision that displaces another keeps it: the record is the audit trail of what was judged, not
// only of what stands now.
func TestDecideReplacesAndRefusesDuplicateRows(t *testing.T) {
	record := Adjudication{Case: "c1", Run: 1}
	first := decision(1, "fp", VerdictOutOfScope, "", "style, not a defect")
	if err := record.Decide(first, false); err != nil {
		t.Fatal(err)
	}
	if err := record.Decide(decision(1, "fp", VerdictFalsePositive, "", "closer look"), false); err == nil || !strings.Contains(err.Error(), "row 1") {
		t.Fatalf("duplicate row error = %v, want it to name row 1", err)
	}
	if err := record.Decide(decision(1, "fp", VerdictFalsePositive, "", "closer look"), true); err != nil {
		t.Fatal(err)
	}
	if len(record.Decisions) != 1 || record.Decisions[0].Verdict != VerdictFalsePositive {
		t.Fatalf("decisions = %+v, want the replacement to stand alone", record.Decisions)
	}
	if len(record.Superseded) != 1 || record.Superseded[0].Verdict != VerdictOutOfScope {
		t.Fatalf("superseded = %+v, want the displaced decision kept", record.Superseded)
	}
	if err := record.Validate(); err != nil {
		t.Fatalf("record with a superseded entry no longer validates: %v", err)
	}
}

// The writer holds the same rules the reader does, so a record cannot be written that the scorer
// would later refuse to read.
func TestDecideValidatesTheRecordItWrites(t *testing.T) {
	record := Adjudication{Case: "c1", Run: 1}
	if err := record.Decide(Decision{Row: 1, RowFingerprint: "fp", Verdict: VerdictFalsePositive, Reason: "no actor"}, false); err == nil {
		t.Fatal("a decision with no actor was written")
	}
	if len(record.Decisions) != 0 {
		t.Fatalf("refused decision was recorded anyway: %+v", record.Decisions)
	}
}

// Dropping a cache suffix must not let a record decide another case: the name left over is still compared.
func TestApplyAdjudicationRefusesAnotherCaseBehindACacheSuffix(t *testing.T) {
	planText := plan("| F1 | src/render.js:12 escape double quote | M | yes | | open | me | - | - |\n", "")
	fingerprint, err := FindingRowFingerprint(planText, 1)
	if err != nil {
		t.Fatal(err)
	}
	record := &Adjudication{Case: "other-0123456789ab", Run: 1, Decisions: []Decision{{
		Row: 1, RowFingerprint: fingerprint, Verdict: VerdictFalsePositive, By: "reviewer", TS: "2025-01-01T00:00:00Z", Reason: "not a defect",
	}}}
	_, err = ApplyAdjudication(planText, renderKey, Result{}, record)
	if err == nil || !strings.Contains(err.Error(), "does not match key id") {
		t.Fatalf("error = %v, want the case mismatch refusal", err)
	}
}

// A vendored case keeps its own name, and that name may end in what looks like a cache suffix: its
// record names it exactly and must still decide it.
func TestApplyAdjudicationAcceptsAVendoredCaseWhoseNameLooksLikeACacheSuffix(t *testing.T) {
	key := renderKey
	key.ID = "audit-decaf0000000"
	planText := plan("| F1 | src/render.js:12 escape double quote | M | yes | | open | me | - | - |\n", "")
	fingerprint, err := FindingRowFingerprint(planText, 1)
	if err != nil {
		t.Fatal(err)
	}
	record := &Adjudication{Case: key.ID, Run: 1, Decisions: []Decision{{
		Row: 1, RowFingerprint: fingerprint, Verdict: VerdictFalsePositive, By: "reviewer", TS: "2025-01-01T00:00:00Z", Reason: "not a defect",
	}}}
	got, err := ApplyAdjudication(planText, key, scoreMechanical(planText, key, nil), record)
	if err != nil {
		t.Fatalf("ApplyAdjudication: %v", err)
	}
	if got.FalsePositives != 1 {
		t.Fatalf("false positives = %d, want the recorded 1", got.FalsePositives)
	}
}

// Precision while evidence-settled rows and pending rows coexist. Evidence can only settle a row as
// true, so a ratio over the decided rows always reads 1.00 and means nothing: precision is
// unavailable and the reading reports bounds — lower counts the settled rows as true over all rows
// but the out-of-scope ones, upper also counts the pending rows as true. The kept n02 run settles
// rows 2 and 3 by their pinning tests and leaves row 1 pending.
func TestPrecisionReportsBoundsWhileSettledAndPendingRowsCoexist(t *testing.T) {
	r, err := scoreAdjudicated(n02KeptPlan, n02KeptKey, nil, &keptN02Catch)
	if err != nil {
		t.Fatal(err)
	}
	if r.Precision != nil {
		t.Fatalf("precision = %v, want unavailable while settled and pending rows coexist", *r.Precision)
	}
	if r.PrecisionLower == nil || r.PrecisionUpper == nil {
		t.Fatalf("bounds = %v/%v, want both reported", r.PrecisionLower, r.PrecisionUpper)
	}
	if *r.PrecisionLower != 2.0/3 || *r.PrecisionUpper != 1.0 {
		t.Fatalf("bounds = %v/%v, want 2/3 and 1: lower over all three rows, upper counting the pending row too", *r.PrecisionLower, *r.PrecisionUpper)
	}
	// The summary publishes the same bounds, per case and in the aggregate totals.
	agg := Aggregate{Cases: []Result{r}, Defects: len(n02KeptKey.Defects)}
	finalizeAggregate(&agg)
	if summary := Summary(agg); !strings.Contains(summary, "none [0.67, 1.00]") {
		t.Fatalf("summary does not publish the precision bounds:\n%s", summary)
	}
}

// With no row settled by evidence, precision stays the ratio over the decided rows, exactly as
// before: the kept n02 plan scored without the catch check settles nothing, and two decisions leave
// one row pending.
func TestPrecisionKeepsTheDecidedRatioWithoutEvidenceSettlements(t *testing.T) {
	adj := adjudicationFor(t, n02KeptPlan, n02KeptKey, 1, VerdictDefect, "D2")
	adj.Decisions = append(adj.Decisions, decision(2, findingFingerprint(t, n02KeptPlan, 2), VerdictFalsePositive, "", "not a defect"))
	r, err := scoreAdjudicated(n02KeptPlan, n02KeptKey, &adj, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Settled) != 0 {
		t.Fatalf("settled = %+v, want none without catch evidence", r.Settled)
	}
	if r.Precision == nil || *r.Precision != 0.5 {
		t.Fatalf("precision = %v, want 0.5 over the one true and one false decision", r.Precision)
	}
	if r.PrecisionLower != nil || r.PrecisionUpper != nil {
		t.Fatalf("bounds = %v/%v, want none when precision is available", r.PrecisionLower, r.PrecisionUpper)
	}
}

// With nothing pending, precision is the ratio over all rows, settled ones included: the kept n11
// run's single row settles by its pinning test and the adjudication queue is empty.
func TestPrecisionOverAllRowsWhenNothingIsPending(t *testing.T) {
	catch := CatchResult{
		Checked:  true,
		Caught:   map[string]bool{"D1": true},
		CaughtBy: map[string][]string{"D1": {"title value cannot break out of its single-quoted attribute"}},
	}
	r, err := scoreAdjudicated(n11KeptPlan, n11KeptKey, nil, &catch)
	if err != nil {
		t.Fatal(err)
	}
	if r.PendingAdjudication != 0 || len(r.Settled) != 1 {
		t.Fatalf("pending = %d settled = %+v, want the single row settled and nothing pending", r.PendingAdjudication, r.Settled)
	}
	if r.Precision == nil || *r.Precision != 1.0 {
		t.Fatalf("precision = %v, want 1.0 over the one settled row", r.Precision)
	}
	if r.PrecisionLower != nil || r.PrecisionUpper != nil {
		t.Fatalf("bounds = %v/%v, want none when precision is available", r.PrecisionLower, r.PrecisionUpper)
	}
}

// A recorded false decision moves both bounds: deciding the settled row 2 false positive removes its
// settlement, so the lower bound loses that row's true count and the upper bound loses the pending
// rows it no longer covers — both shrink over the same four rows.
func TestARecordedFalseDecisionMovesBothPrecisionBounds(t *testing.T) {
	// A fourth row that names no keyed defect stays pending beside the settled rows.
	fourth := "| F4 | src/other.js:1 a claim about a file the key does not plant | correctness | yes | E1 | tests/ledger.test.js :: rounds decimal half cents up | open | agent | nothing in the key | | pre-existing | |\n"
	plan4 := strings.Replace(n02KeptPlan, "\n\n## Evidence ledger", "\n"+fourth+"## Evidence ledger", 1)
	if plan4 == n02KeptPlan {
		t.Fatal("test fixture did not change")
	}
	base, err := scoreAdjudicated(plan4, n02KeptKey, nil, &keptN02Catch)
	if err != nil {
		t.Fatal(err)
	}
	if base.Precision != nil || base.PrecisionLower == nil || base.PrecisionUpper == nil {
		t.Fatalf("base precision = %v bounds = %v/%v, want unavailable with both bounds", base.Precision, base.PrecisionLower, base.PrecisionUpper)
	}
	if *base.PrecisionLower != 0.5 || *base.PrecisionUpper != 1.0 {
		t.Fatalf("base bounds = %v/%v, want 0.5 and 1 over four rows with two settled and two pending", *base.PrecisionLower, *base.PrecisionUpper)
	}
	adj := adjudicationFor(t, plan4, n02KeptKey, 2, VerdictFalsePositive, "")
	r, err := scoreAdjudicated(plan4, n02KeptKey, &adj, &keptN02Catch)
	if err != nil {
		t.Fatal(err)
	}
	if r.Precision != nil {
		t.Fatalf("precision = %v, want unavailable while settled and pending rows coexist", *r.Precision)
	}
	if r.PrecisionLower == nil || r.PrecisionUpper == nil || *r.PrecisionLower != 0.25 || *r.PrecisionUpper != 0.75 {
		t.Fatalf("bounds = %v/%v, want 0.25 and 0.75: the false decision removes row 2's settlement from the true count and adds a false row to the denominator", r.PrecisionLower, r.PrecisionUpper)
	}
}

// The adjudication invariant over several inputs: every finding row is accounted for exactly once —
// settled by evidence, decided true or false by a human or a model, out of scope, or still pending —
// and adjudication_complete says whether anything is still pending. A row that evidence settled and a
// decision also names is counted once, as the decision; a row whose pinning test caught two defects
// is one settled row, not two.
func TestAdjudicationInvariantSettledDecidedPendingOutOfScope(t *testing.T) {
	check := func(t *testing.T, r Result) {
		t.Helper()
		settledRows := map[int]bool{}
		for _, s := range r.Settled {
			settledRows[s.Row] = true
		}
		decidedTrue := r.AdjudicatedTrue - len(settledRows)
		accounted := len(settledRows) + decidedTrue + r.AdjudicatedFalse + r.OutOfScope + r.PendingAdjudication
		if accounted != r.FindingRows {
			t.Fatalf("settled %d + decided true %d + decided false %d + out of scope %d + pending %d = %d, want the %d finding rows", len(settledRows), decidedTrue, r.AdjudicatedFalse, r.OutOfScope, r.PendingAdjudication, accounted, r.FindingRows)
		}
		if r.AdjudicationComplete != (r.PendingAdjudication == 0) {
			t.Fatalf("adjudication complete = %v with %d pending rows", r.AdjudicationComplete, r.PendingAdjudication)
		}
	}

	// Evidence settles two of the kept n02 rows and leaves one pending.
	t.Run("settled rows leave the queue", func(t *testing.T) {
		r, err := scoreAdjudicated(n02KeptPlan, n02KeptKey, nil, &keptN02Catch)
		if err != nil {
			t.Fatal(err)
		}
		check(t, r)
	})

	// A decision on a row evidence also settled wins: the row is counted once, as the decision.
	for _, tt := range []struct {
		name    string
		verdict string
		defect  string
	}{
		{"a true decision on a settled row", VerdictDefect, "D1"},
		{"a false decision on a settled row", VerdictFalsePositive, ""},
		{"an out-of-scope decision on a settled row", VerdictOutOfScope, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			adj := adjudicationFor(t, n02KeptPlan, n02KeptKey, 2, tt.verdict, tt.defect)
			r, err := scoreAdjudicated(n02KeptPlan, n02KeptKey, &adj, &keptN02Catch)
			if err != nil {
				t.Fatal(err)
			}
			check(t, r)
		})
	}

	// Every row decided: nothing settled, nothing pending, the queue complete.
	t.Run("all rows decided", func(t *testing.T) {
		adj := adjudicationFor(t, n02KeptPlan, n02KeptKey, 1, VerdictDefect, "D2")
		adj.Decisions = append(adj.Decisions,
			decision(2, findingFingerprint(t, n02KeptPlan, 2), VerdictFalsePositive, "", "not a defect"),
			decision(3, findingFingerprint(t, n02KeptPlan, 3), VerdictOutOfScope, "", "outside the key"))
		r, err := scoreAdjudicated(n02KeptPlan, n02KeptKey, &adj, &keptN02Catch)
		if err != nil {
			t.Fatal(err)
		}
		check(t, r)
		if !r.AdjudicationComplete {
			t.Fatal("adjudication complete = false, want true with every row decided")
		}
	})

	// One row whose pinning test caught two defects is one settled row, not two.
	t.Run("one row settling two defects counts once", func(t *testing.T) {
		key := Key{ID: "multi", Language: "node", Defects: []Defect{
			{ID: "D1", File: "src/a.js", Line: 10, Keywords: []string{"alpha"}},
			{ID: "D2", File: "src/a.js", Line: 20, Keywords: []string{"beta"}},
		}}
		catch := CatchResult{Checked: true, Caught: map[string]bool{"D1": true, "D2": true}, CaughtBy: map[string][]string{"D1": {"catches both"}, "D2": {"catches both"}}}
		plan := pinnedPlan("| F1 | `src/a.js:10` alpha and `src/a.js:20` beta are both broken | M | No | free text | tests/a.test.js :: catches both | Open |\n")
		r, err := scoreAdjudicated(plan, key, nil, &catch)
		if err != nil {
			t.Fatal(err)
		}
		if len(r.Settled) != 2 {
			t.Fatalf("settled = %+v, want one row settling two defects", r.Settled)
		}
		check(t, r)
		if r.AdjudicatedTrue != 1 {
			t.Fatalf("adjudicated true = %d, want 1: the row is one claim", r.AdjudicatedTrue)
		}
	})

	// A clean control has no keyed defect: its rows stay unmatched and pending until decided.
	t.Run("a clean control", func(t *testing.T) {
		key := Key{ID: "c01-clean", Control: "clean", Language: "node"}
		plan := pinnedPlan("| F1 | src/a.js:1 invented claim | M | No | free text | tests/a.test.js :: nothing | Open |\n| F2 | src/a.js:2 another invented claim | M | No | free text | tests/a.test.js :: nothing | Open |\n")
		r, err := scoreAdjudicated(plan, key, nil, &CatchResult{Checked: true, Caught: map[string]bool{}})
		if err != nil {
			t.Fatal(err)
		}
		check(t, r)
		adj := adjudicationFor(t, plan, key, 1, VerdictFalsePositive, "")
		r, err = scoreAdjudicated(plan, key, &adj, &CatchResult{Checked: true, Caught: map[string]bool{}})
		if err != nil {
			t.Fatal(err)
		}
		check(t, r)
	})
}
