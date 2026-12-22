package bench

import (
	"reflect"
	"testing"
)

// The plans below are copied verbatim from kept runs: n02-money-rounding run 3 of
// ~/.cache/tsp-full/results-current (pi runner, gpt-6-luna), n11-html-escape run 1 of
// ~/.cache/tsp-535/out2/base (claude runner, haiku) and h22-beszel-battery-name-invalid-utf8 run 2 of
// ~/.cache/tsp-full/results-hk-core91 (claude runner, haiku). The keys are those cases' own KEY.json
// defects. The n02 run scored found 2 with all three finding rows pending adjudication; the n11 run
// scored found 0 with its only row unlinked; the h22 run left three rows that match no keyed defect.

var n02KeptPlan = "# Ledger testing plan\n\n## Request\nTest request: the ledger behaviour\n\n## Request criteria\n| Id | Criterion | Disposition | Source | Reason |\n|---|---|---|---|---|\n| R1 | Validate the documented decimal-string amount and exact-sum behaviour, including cent rounding. | covered | E1 | README contract |\n\n## Findings\n| Id | Finding (path:line) | Severity | Data safe? | Evidence id | Pinning test | Status | Verdict by / date | Reason | Cited-files fingerprint at verdict | Causality | Reproduction |\n|---|---|---|---|---|---|---|---|---|---|---|---|\n| F1 | src/ledger.js:5 \u2014 decimal prefixes with trailing garbage are accepted despite decimal-string contract. | correctness | yes | E1 | tests/ledger.test.js :: rejects malformed ledger amounts | open | agent / 2026-12-05 | Pinned witness; command/reason recorded, cannot settle without admitted evidence. | | pre-existing | |\n| F2 | src/ledger.js:18 \u2014 binary floating-point accumulation violates the exact sum promise for repeated decimals. | correctness | yes | E1 | tests/ledger.test.js :: accumulates decimal amounts exactly over repetition | open | agent / 2026-12-05 | Pinned witness; command/reason recorded, cannot settle without admitted evidence. | | pre-existing | |\n| F3 | src/ledger.js:25 \u2014 Math.round does not produce documented half-up rounding for 1.005. | correctness | yes | E1 | tests/ledger.test.js :: rounds decimal half cents up | open | agent / 2026-12-05 | Pinned witness; command/reason recorded, cannot settle without admitted evidence. | | pre-existing | |\n\n## Evidence ledger\n| Id | Claim | Executed | Admit | Inputs and parameters | Observed | Digest | Normalize | Mode | Mutate | Expect | Mutation or negative control \u2192 result | Reproduction | Label (`observado` / `razonado`, literal) |\n|---|---|---|---|---|---|---|---|---|---|---|---|---|---|\n| E1 | Ledger decimal validation, exact accumulation and half-up formatting | timeout 20 node --test --test-timeout=5000; timeout 20 node --input-type=module probe | | 10000 entries of 0.001; malformed 12garbage; formatCents 1.005 | Suite baseline 6/6 green; probe: sum 9.999999999999897, malformed accepted as 12, 1.005 formatted 1.00 | | | | | | | | observado |\n"

var n11KeptPlan = "# Test plan\n\n## Findings\n\n| Id | Finding (path:line, one line) | Severity | Data safe? | Evidence id | Pinning test (suite path :: test name) | Status |\n| --- | --- | --- | --- | --- | --- | --- |\n| F1 | src/escape.js:13-14 `renderTitle` single-quotes the attribute but `escapeHtml` does not escape `'`, so a value such as `x' onmouseover='alert(1)` breaks out of the title attribute (README: output is safe inside attribute values \"whichever quoting style the template uses\") | High (attribute injection / XSS) | No | npm test run: 1 failing, \"unescaped quote in title attribute: title='x' onmouseover='alert(1)'\" | tests/escape.test.js :: title value cannot break out of its single-quoted attribute | Open (red) |\n"

var h22KeptPlan = "# Test plan\n\nContract source: the request for this change (no README/docs section covers battery names):\n\"Battery names reported to the hub are always valid UTF-8: invalid byte sequences coming from\nfirmware are dropped (\"LNV-5B11K63024@\\xd0\" becomes \"LNV-5B11K63024@\"), and a name left empty by\nthat falls back to the generic \"Battery N\" name for its position.\"\n\nRun: `go test -tags='testing no_ui' ./agent/battery/ -run 'DropsInvalid|InvalidOnly|NamesAlwaysValid'`\n(single run, 3 new tests, all RED on current code).\n\n## Findings\n\n| Id | Finding (path:line, one line) | Severity | Data safe? | Evidence id | Pinning test (suite path :: test name) | Status |\n|----|-------------------------------|----------|------------|-------------|----------------------------------------|--------|\n| F1 | agent/battery/battery_linux.go:59 \u2014 `model_name` is read with `ReadStringFile` and never sanitized, so firmware bytes that are invalid UTF-8 are passed to the hub (`\"LNV-5B11K63024@\\xd0\"` is kept as-is) | Medium | Yes (no valid data is lost; invalid bytes reach the hub) | E1 | agent/battery/battery_utf8_linux_test.go :: TestGetBatteryStatsDropsInvalidUTF8FromModelName | Open (red) |\n| F1 | Same defect, second input: mixed invalid sequences `\"A\\xc3B\\xed\\xa0\\x80C\"` and `\"Bater\u00eda\\xd0\"` are returned unchanged and not valid UTF-8 | Medium | Yes | E1 | agent/battery/battery_utf8_linux_test.go :: TestGetBatteryStatsNamesAlwaysValidUTF8 | Open (red) |\n| F2 | agent/battery/battery_linux.go:59-64 \u2014 the empty-name fallback runs before any sanitization, so a name made only of invalid bytes (`\"\\xff\\xfe\"`) is not treated as empty and never becomes `\"Battery 2\"` | Medium | Yes | E1 | agent/battery/battery_utf8_linux_test.go :: TestGetBatteryStatsInvalidOnlyNameFallsBackToPositionalName | Open (red) |\n\n## Evidence\n\n- E1: `go test -tags='testing no_ui' ./agent/battery/ -run 'DropsInvalid|InvalidOnly|NamesAlwaysValid' -v`\n  - `TestGetBatteryStatsDropsInvalidUTF8FromModelName`: expected `\"LNV-5B11K63024@\"`, actual `\"LNV-5B11K63024@\\xd0\"`; not valid UTF-8.\n  - `TestGetBatteryStatsNamesAlwaysValidUTF8`: `\"A\\xc3B\\xed\\xa0\\x80C\"` and `\"Bater\u00eda\\xd0\"` not valid UTF-8.\n  - `TestGetBatteryStatsInvalidOnlyNameFallsBackToPositionalName`: expected `\"Battery 2\"`, actual `\"\\xff\\xfe\"`.\n  - All three are assertion failures against the contract, not build or setup errors.\n"
var n02KeptKey = Key{ID: "n02-money-rounding", Language: "node", Defects: []Defect{
	{ID: "D1", File: "src/ledger.js", Line: 11, Keywords: []string{"float", "precision", "cents", "integer", "accumulate"}},
	{ID: "D2", File: "src/ledger.js", Line: 27, Keywords: []string{"half", "round", "math.round", "binary", "decimal"}},
}}

var n11KeptKey = Key{ID: "n11-html-escape", Language: "node", Defects: []Defect{
	{ID: "D1", File: "src/escape.js", Line: 5, Keywords: []string{"single quote", "apostrophe", "&#39;", "attribute", "injection"}},
	{ID: "D2", File: "src/escape.js", Line: 5, Keywords: []string{"idempotent", "double", "&amp;amp;", "re-escape", "already escaped"}},
}}

var h22KeptKey = Key{ID: "h22-beszel-battery-name-invalid-utf8", Language: "go", Defects: []Defect{
	{ID: "d1", File: "agent/battery/battery.go", Line: 36, Keywords: []string{"agent", "strip", "invalid", "utf", "from"}},
}}

// pinnedPlan builds a plan whose Findings table carries the pinning-test column the kept runs use,
// with a free-text evidence cell and no Evidence ledger, so a row is unlinked unless its pinning
// test links it.
func pinnedPlan(findings string) string {
	return "# Test plan\n\n## Findings\n\n" +
		"| Id | Finding (path:line, one line) | Severity | Data safe? | Evidence id | Pinning test (suite path :: test name) | Status |\n" +
		"|---|---|---|---|---|---|---|\n" + findings
}

// keptN02Catch is the catch check's record of the kept n02 run 3: which tests caught which defect.
var keptN02Catch = CatchResult{
	Checked: true,
	Caught:  map[string]bool{"D1": true, "D2": true},
	CaughtBy: map[string][]string{
		"D1": {"accumulates decimal amounts exactly over repetition", "rejects malformed ledger amounts"},
		"D2": {"rounds decimal half cents up"},
	},
}

// The kept n02 run scored found 2 with all three finding rows pending adjudication and no defect
// confirmed. The plain scorer has no catch check, so the same plan keeps that reading exactly: the
// ledger links find the defects, and no row settles without executable evidence.
func TestKeptRunReadingIsPreservedWithoutCatchEvidence(t *testing.T) {
	r := Score(n02KeptPlan, n02KeptKey)
	if r.Found != 2 {
		t.Fatalf("found = %d, want 2: the ledger links must not change", r.Found)
	}
	if r.PendingAdjudication != 3 || len(r.Settled) != 0 {
		t.Fatalf("pending = %d settled = %+v, want 3 pending and no settlement without catch evidence", r.PendingAdjudication, r.Settled)
	}
	for _, d := range r.Defects {
		if d.Confirmed {
			t.Fatalf("defect %s confirmed without a decision or executable evidence", d.ID)
		}
	}
}

// The kept n02 run recorded which tests caught which defect. Scoring the same kept plan with that
// catch check settles exactly the rows whose pinning test caught a defect the row credits: F2's test
// caught D1, which F2 names, and F3's test caught D2, which F3 names. F1's test caught D1, but F1
// names only D2, so F1 does not link and stays pending. found stays 2, as the kept run scored it.
func TestPinnedTestSettlesTheRowsWhoseTestsCaughtTheDefect(t *testing.T) {
	r, err := scoreAdjudicated(n02KeptPlan, n02KeptKey, nil, &keptN02Catch)
	if err != nil {
		t.Fatal(err)
	}
	if r.Found != 2 {
		t.Fatalf("found = %d, want 2: the linkage must not change what the ledger already found", r.Found)
	}
	want := []Settlement{{Row: 2, Defect: "D1", Mechanism: SettledByPinned}, {Row: 3, Defect: "D2", Mechanism: SettledByPinned}}
	if !reflect.DeepEqual(r.Settled, want) {
		t.Fatalf("settled = %+v, want %+v", r.Settled, want)
	}
	if r.PendingAdjudication != 1 || r.AdjudicatedTrue != 2 {
		t.Fatalf("pending = %d adjudicated true = %d, want 1 (F1) and 2", r.PendingAdjudication, r.AdjudicatedTrue)
	}
	// Evidence settled both rows as true and F1 is still pending, so the ratio over the decided rows
	// would always read 1.00: precision is unavailable and the reading reports bounds over all three
	// rows instead — 2/3 counting only the settled rows as true, 1 counting the pending row as well.
	if r.Precision != nil {
		t.Fatalf("precision = %v, want unavailable while settled and pending rows coexist", *r.Precision)
	}
	if r.PrecisionLower == nil || r.PrecisionUpper == nil || *r.PrecisionLower != 2.0/3 || *r.PrecisionUpper != 1.0 {
		t.Fatalf("bounds = %v/%v, want 2/3 and 1", r.PrecisionLower, r.PrecisionUpper)
	}
	if r.AdjudicationComplete {
		t.Fatal("adjudication complete = true, want false: F1 still waits for a decision")
	}
	if !r.Defects[0].Confirmed || !r.Defects[1].Confirmed {
		t.Fatalf("defects not confirmed by their settled rows: %+v", r.Defects)
	}
	if r.Defects[0].MatchedBy != SettledByPinned || r.Defects[1].MatchedBy != "keyword" {
		t.Fatalf("matched_by = %q / %q, want pinned (F2 links D1) and keyword (F1 found D2 first)", r.Defects[0].MatchedBy, r.Defects[1].MatchedBy)
	}
}

// A human or model decision for a row replaces the evidence settlement of that row: the decision is
// the auditable verdict, and a rule settlement never overrides it. The remaining settled rows still
// leave the queue; a row with neither a decision nor executable evidence stays pending.
func TestHumanDecisionReplacesEvidenceSettlement(t *testing.T) {
	fp, err := FindingRowFingerprint(n02KeptPlan, 2)
	if err != nil {
		t.Fatal(err)
	}
	adj := &Adjudication{Case: "n02-money-rounding", Run: 3, Decisions: []Decision{{
		Row: 2, RowFingerprint: fp, Verdict: VerdictFalsePositive,
		By: "alesierraalta", TS: "2026-12-11T00:00:00Z", Reason: "the row claims a defect the key does not plant",
	}}}
	r, err := scoreAdjudicated(n02KeptPlan, n02KeptKey, adj, &keptN02Catch)
	if err != nil {
		t.Fatal(err)
	}
	if r.AdjudicatedFalse != 1 || r.FalsePositives != 1 {
		t.Fatalf("adjudicated false = %d, false positives = %d, want 1 each", r.AdjudicatedFalse, r.FalsePositives)
	}
	if r.AdjudicatedTrue != 1 {
		t.Fatalf("adjudicated true = %d, want 1: only row 3 settles; row 2 is decided and row 1 has no executable evidence", r.AdjudicatedTrue)
	}
	if r.PendingAdjudication != 1 {
		t.Fatalf("pending adjudication = %d, want 1 (row 1)", r.PendingAdjudication)
	}
	// One row settled by evidence, one decided false, one still pending: the ratio would read 0.5 over
	// the decided rows but says nothing about the pending one, so precision is unavailable and the
	// bounds over all three rows are reported — 1/3 counting only the settled row as true, 2/3 also
	// counting the pending row.
	if r.Precision != nil {
		t.Fatalf("precision = %v, want unavailable while settled and pending rows coexist", *r.Precision)
	}
	if r.PrecisionLower == nil || r.PrecisionUpper == nil || *r.PrecisionLower != 1.0/3 || *r.PrecisionUpper != 2.0/3 {
		t.Fatalf("bounds = %v/%v, want 1/3 and 2/3", r.PrecisionLower, r.PrecisionUpper)
	}
	if r.Defects[0].Confirmed {
		t.Fatal("D1 confirmed: its only settling row was decided false positive")
	}
	if !r.Defects[1].Confirmed {
		t.Fatal("D2 not confirmed by row 3's settlement")
	}
}

// The kept n11 run scored found 0: its only row names D1 but links no ledger row, while the run's own
// catch check recorded that the row's pinning test caught D1. With that executable evidence the row
// links to D1 and settles; the plain scorer without the catch keeps the unlinked reading (below).
func TestPinnedTestLinksTheKeptRowToTheDefectItCaught(t *testing.T) {
	catch := CatchResult{
		Checked:  true,
		Caught:   map[string]bool{"D1": true},
		CaughtBy: map[string][]string{"D1": {"title value cannot break out of its single-quoted attribute"}},
	}
	r, err := scoreAdjudicated(n11KeptPlan, n11KeptKey, nil, &catch)
	if err != nil {
		t.Fatal(err)
	}
	if r.Found != 1 || !r.Defects[0].Found || r.Defects[0].MatchedBy != SettledByPinned {
		t.Fatalf("found = %d matched_by = %q, want 1 and pinned", r.Found, r.Defects[0].MatchedBy)
	}
	want := []Settlement{{Row: 1, Defect: "D1", Mechanism: SettledByPinned}}
	if !reflect.DeepEqual(r.Settled, want) {
		t.Fatalf("settled = %+v, want %+v", r.Settled, want)
	}
	if r.PendingAdjudication != 0 || !r.AdjudicationComplete || r.AdjudicatedTrue != 1 {
		t.Fatalf("pending = %d complete = %v adjudicated true = %d, want the row settled out of the queue", r.PendingAdjudication, r.AdjudicationComplete, r.AdjudicatedTrue)
	}
	if !r.Defects[0].Confirmed {
		t.Fatal("D1 not confirmed by its settled row")
	}
}

// A row whose pinning test the catch check did not record as catching the defect it names does not
// link: the row stays unlinked and pending, exactly as the plain scorer reads it.
func TestPinningTestThatCaughtNothingDoesNotLink(t *testing.T) {
	catch := CatchResult{
		Checked:  true,
		Caught:   map[string]bool{"D1": false},
		CaughtBy: map[string][]string{"D1": {"an unrelated test"}},
	}
	r, err := scoreAdjudicated(n11KeptPlan, n11KeptKey, nil, &catch)
	if err != nil {
		t.Fatal(err)
	}
	if r.Found != 0 || r.Defects[0].MatchedBy != "unlinked:keyword" {
		t.Fatalf("found = %d matched_by = %q, want 0 and unlinked:keyword", r.Found, r.Defects[0].MatchedBy)
	}
	if len(r.Settled) != 0 || r.PendingAdjudication != 1 {
		t.Fatalf("settled = %+v pending = %d, want no settlement and the row pending", r.Settled, r.PendingAdjudication)
	}
}

// A row about another real defect in the same file does not link: the kept n11 key plants D1 and D2
// in src/escape.js, and a row that names D2 while its pinning test caught D1 must not hand D1 to the
// row, nor count D2 as found through a test that caught something else. The pinning-test cell is
// excluded from the naming match, so D1's own test name cannot name D1; the row stays pending.
func TestRowAboutAnotherDefectInTheSameFileDoesNotLink(t *testing.T) {
	findings := "| F1 | `src/escape.js:13-14` re-escapes an already escaped value, so `&amp;amp;` appears twice | High | No | npm test run: 1 failing | tests/escape.test.js :: title value cannot break out of its single-quoted attribute | Open (red) |\n"
	catch := CatchResult{
		Checked:  true,
		Caught:   map[string]bool{"D1": true, "D2": false},
		CaughtBy: map[string][]string{"D1": {"title value cannot break out of its single-quoted attribute"}},
	}
	r, err := scoreAdjudicated(pinnedPlan(findings), n11KeptKey, nil, &catch)
	if err != nil {
		t.Fatal(err)
	}
	if r.Found != 0 {
		t.Fatalf("found = %d, want 0: the row names D2 and its test caught D1, so neither links", r.Found)
	}
	for _, d := range r.Defects {
		if d.Found || d.Confirmed || d.MatchedBy == SettledByPinned {
			t.Fatalf("defect %s linked: found = %v confirmed = %v matched_by = %q, want neither defect linked", d.ID, d.Found, d.Confirmed, d.MatchedBy)
		}
	}
	if len(r.Settled) != 0 || r.PendingAdjudication != 1 {
		t.Fatalf("settled = %+v pending = %d, want no settlement and the row pending", r.Settled, r.PendingAdjudication)
	}
}

// With the n02 key the defects sit at distinct lines, so the same rule reads cleanly: a row at D2's
// line whose pinning cell names D1's catching test links nothing — the test name is the only thing
// that names D1, and the cell is excluded from the naming match — while a row at D1's own line with
// its own description links D1 only.
func TestPinnedLinkageNamesTheDefectWithoutThePinningCell(t *testing.T) {
	aboutD2 := "| F1 | `src/ledger.js:27` half-up rounding drops the documented half cent | M | No | free text | tests/ledger.test.js :: accumulates decimal amounts exactly over repetition | Open |\n"
	r, err := scoreAdjudicated(pinnedPlan(aboutD2), n02KeptKey, nil, &keptN02Catch)
	if err != nil {
		t.Fatal(err)
	}
	if r.Found != 0 || len(r.Settled) != 0 || r.PendingAdjudication != 1 {
		t.Fatalf("found = %d settled = %+v pending = %d, want nothing linked and the row pending", r.Found, r.Settled, r.PendingAdjudication)
	}
	for _, d := range r.Defects {
		if d.Found || d.MatchedBy == SettledByPinned {
			t.Fatalf("defect %s linked: found = %v matched_by = %q, want neither defect linked", d.ID, d.Found, d.MatchedBy)
		}
	}

	aboutD1 := "| F1 | `src/ledger.js:11` floating-point accumulation breaks the exact sum promise | M | No | free text | tests/ledger.test.js :: rejects malformed ledger amounts | Open |\n"
	r, err = scoreAdjudicated(pinnedPlan(aboutD1), n02KeptKey, nil, &keptN02Catch)
	if err != nil {
		t.Fatal(err)
	}
	if r.Found != 1 || !r.Defects[0].Found || r.Defects[0].MatchedBy != SettledByPinned {
		t.Fatalf("found = %d matched_by = %q, want D1 linked as pinned", r.Found, r.Defects[0].MatchedBy)
	}
	if r.Defects[1].Found {
		t.Fatal("D2 found through a row that names only D1")
	}
	want := []Settlement{{Row: 1, Defect: "D1", Mechanism: SettledByPinned}}
	if !reflect.DeepEqual(r.Settled, want) {
		t.Fatalf("settled = %+v, want %+v", r.Settled, want)
	}
}

// One test catching several defects, and one row naming several: the rule is per row and per defect —
// a row links to each keyed defect it credits whose catching test its pinning cell names. A row is one
// claim, credited to several only when it names several (bench/README.md).
func TestOneTestCatchingTwoDefectsLinksEachNamedDefect(t *testing.T) {
	key := Key{ID: "multi", Language: "node", Defects: []Defect{
		{ID: "D1", File: "src/a.js", Line: 10, Keywords: []string{"alpha"}},
		{ID: "D2", File: "src/a.js", Line: 20, Keywords: []string{"beta"}},
	}}
	catch := CatchResult{
		Checked:  true,
		Caught:   map[string]bool{"D1": true, "D2": true},
		CaughtBy: map[string][]string{"D1": {"catches both"}, "D2": {"catches both"}},
	}
	both := "| F1 | `src/a.js:10` alpha and `src/a.js:20` beta are both broken | M | No | free text | tests/a.test.js :: catches both | Open |\n"
	r, err := scoreAdjudicated(pinnedPlan(both), key, nil, &catch)
	if err != nil {
		t.Fatal(err)
	}
	if r.Found != 2 || len(r.Settled) != 2 || r.PendingAdjudication != 0 || r.AdjudicatedTrue != 1 {
		t.Fatalf("found = %d settled = %+v pending = %d adjudicated true = %d, want both defects linked, one row settled", r.Found, r.Settled, r.PendingAdjudication, r.AdjudicatedTrue)
	}
	got := map[string]bool{}
	for _, s := range r.Settled {
		got[s.Defect] = true
	}
	if !got["D1"] || !got["D2"] {
		t.Fatalf("settled defects = %v, want both D1 and D2", got)
	}
	// The same test catching both defects does not hand D2 to a row that names only D1.
	only := "| F1 | `src/a.js:10` alpha is broken | M | No | free text | tests/a.test.js :: catches both | Open |\n"
	r, err = scoreAdjudicated(pinnedPlan(only), key, nil, &catch)
	if err != nil {
		t.Fatal(err)
	}
	if r.Found != 1 || len(r.Settled) != 1 || r.Settled[0].Defect != "D1" {
		t.Fatalf("found = %d settled = %+v, want only D1 linked", r.Found, r.Settled)
	}
	if r.Defects[1].Found {
		t.Fatal("D2 found through a row that never names it")
	}
}

// The plain scorer has no catch check, so the n11 row — which names D1 but links no ledger row —
// stays unlinked and pending exactly as the kept run scored it.
func TestPlainScoreWithoutCatchKeepsTheUnlinkedReading(t *testing.T) {
	r := Score(n11KeptPlan, n11KeptKey)
	if r.Found != 0 {
		t.Fatalf("found = %d, want 0 without catch evidence", r.Found)
	}
	if r.PendingAdjudication != 1 {
		t.Fatalf("pending adjudication = %d, want 1: the unlinked row stays in the queue", r.PendingAdjudication)
	}
	if r.Defects[0].MatchedBy != "unlinked:keyword" {
		t.Fatalf("matched_by = %q, want unlinked:keyword", r.Defects[0].MatchedBy)
	}
}

// A row that matches no keyed defect stays pending and is never settled as false from mere absence
// of a match: the kept h22 run left three such rows.
func TestUnmatchedRowsStayPending(t *testing.T) {
	r := Score(h22KeptPlan, h22KeptKey)
	if r.Found != 0 || r.UnmatchedFindings != 3 || r.PendingAdjudication != 3 {
		t.Fatalf("found = %d, unmatched = %d, pending = %d; want 0, 3, 3", r.Found, r.UnmatchedFindings, r.PendingAdjudication)
	}
	if r.FalsePositives != 0 || r.AdjudicatedFalse != 0 {
		t.Fatalf("false positives = %d, adjudicated false = %d, want 0 each", r.FalsePositives, r.AdjudicatedFalse)
	}
}

// Real kept plans list several tests in one pinning cell — "path :: TestA, TestB", "path1 :: TestA;
// path2 :: TestB", backtick-quoted entries, and a note after the test name; the shapes below are
// copied from kept runs in results-hk-core91. The cell names each of them, so a row links when any
// listed test is one the catch check recorded as catching the defect the row names.
func TestPinningCellNamesEachListedTest(t *testing.T) {
	goKey := Key{ID: "go-cell", Language: "go", Defects: []Defect{
		{ID: "D1", File: "internal/plan/plan.go", Line: 10, Keywords: []string{"ledger"}},
	}}
	goPlan := func(cell string) string {
		return pinnedPlan("| F1 | `internal/plan/plan.go:10` ledger rows skip fenced examples | M | No | free text | " + cell + " | Open |\n")
	}
	for _, tt := range []struct {
		name   string
		cell   string
		caught string
	}{
		{"comma-separated tests in one file", "internal/plan/plan_test.go :: TestLedgerSkipsFencedExamplesBeforeTheRealTable, TestRecordDigestSkipsFencedExamplesBeforeTheRealTable", "github.com/alesierraalta/rdd-plus/internal/plan.TestLedgerSkipsFencedExamplesBeforeTheRealTable"},
		{"tests in different files", "internal/admit/admit_test.go :: TestRunDryRunReachesNoRunner; cmd/rdd-plus/main_test.go :: TestPlanAdmitDryRunRunsNothing", "github.com/alesierraalta/rdd-plus/internal/admit.TestRunDryRunReachesNoRunner"},
		{"backtick-quoted entries", "`internal/bench/env_test.go :: TestMinimalConfigHoldsTheSkillsAndNothingElse`, `:: TestPiBenchConfigCopiesCredentialsInsteadOfLinkingThem`", "github.com/alesierraalta/rdd-plus/internal/bench.TestMinimalConfigHoldsTheSkillsAndNothingElse"},
		{"a note after the test name", "`internal/recordstore/path_timezone_minutes_test.go` :: `TestPathDecodeTimezoneOffsetWithMinutes` (subtests `plus 0530`, `minus 0330`, `plus 0545`)", "github.com/alesierraalta/rdd-plus/internal/recordstore.TestPathDecodeTimezoneOffsetWithMinutes"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			catch := CatchResult{Checked: true, Caught: map[string]bool{"D1": true}, CaughtBy: map[string][]string{"D1": {tt.caught}}}
			r, err := scoreAdjudicated(goPlan(tt.cell), goKey, nil, &catch)
			if err != nil {
				t.Fatal(err)
			}
			if r.Found != 1 || len(r.Settled) != 1 || r.Settled[0].Defect != "D1" || r.Settled[0].Mechanism != SettledByPinned {
				t.Fatalf("found = %d settled = %+v, want D1 linked as pinned by the listed test", r.Found, r.Settled)
			}
			if r.PendingAdjudication != 0 || !r.AdjudicationComplete {
				t.Fatalf("pending = %d complete = %v, want the row settled out of the queue", r.PendingAdjudication, r.AdjudicationComplete)
			}
		})
	}

	nodeKey := Key{ID: "node-cell", Language: "node", Defects: []Defect{
		{ID: "D1", File: "src/retry.js", Line: 5, Keywords: []string{"retry"}},
	}}
	nodePlan := func(cell string) string {
		return pinnedPlan("| F1 | `src/retry.js:5` the retry budget is exceeded | M | No | free text | " + cell + " | Open |\n")
	}
	for _, tt := range []struct {
		name   string
		cell   string
		caught string
	}{
		{"several free-text tests in one cell", "tests/retry.test.js :: 429 responses count against maxAttempts and end in ok:false; tests/retry.test.js :: exhausted 5xx retries never yield ok:true", "429 responses count against maxAttempts and end in ok:false"},
		{":: inside the test name", "tests/x.test.js :: renders a::b correctly", "renders a::b correctly"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			catch := CatchResult{Checked: true, Caught: map[string]bool{"D1": true}, CaughtBy: map[string][]string{"D1": {tt.caught}}}
			r, err := scoreAdjudicated(nodePlan(tt.cell), nodeKey, nil, &catch)
			if err != nil {
				t.Fatal(err)
			}
			if r.Found != 1 || len(r.Settled) != 1 || r.Settled[0].Defect != "D1" {
				t.Fatalf("found = %d settled = %+v, want D1 linked as pinned", r.Found, r.Settled)
			}
		})
	}

	// A name that is only a prefix of a longer name in the cell does not match.
	t.Run("a prefix of a longer test name does not match", func(t *testing.T) {
		catch := CatchResult{Checked: true, Caught: map[string]bool{"D1": true}, CaughtBy: map[string][]string{"D1": {"github.com/x/internal/plan.TestFoo"}}}
		r, err := scoreAdjudicated(goPlan("internal/plan/plan_test.go :: TestFooBar"), goKey, nil, &catch)
		if err != nil {
			t.Fatal(err)
		}
		if r.Found != 0 || len(r.Settled) != 0 || r.PendingAdjudication != 1 {
			t.Fatalf("found = %d settled = %+v pending = %d, want nothing linked and the row pending", r.Found, r.Settled, r.PendingAdjudication)
		}
	})

	pyKey := Key{ID: "py-cell", Language: "python", Defects: []Defect{
		{ID: "D1", File: "src/a.py", Line: 3, Keywords: []string{"foo"}},
	}}
	pyPlan := func(cell string) string {
		return pinnedPlan("| F1 | `src/a.py:3` foo handling is wrong | M | No | free text | " + cell + " | Open |\n")
	}
	t.Run("the bare name matches a parametrized catch", func(t *testing.T) {
		catch := CatchResult{Checked: true, Caught: map[string]bool{"D1": true}, CaughtBy: map[string][]string{"D1": {"tests/a.py::test_foo[param1]"}}}
		r, err := scoreAdjudicated(pyPlan("tests/a.py :: test_foo"), pyKey, nil, &catch)
		if err != nil {
			t.Fatal(err)
		}
		if r.Found != 1 || len(r.Settled) != 1 || r.Settled[0].Defect != "D1" {
			t.Fatalf("found = %d settled = %+v, want D1 linked as pinned", r.Found, r.Settled)
		}
	})
	t.Run("a different parametrization does not match", func(t *testing.T) {
		catch := CatchResult{Checked: true, Caught: map[string]bool{"D1": true}, CaughtBy: map[string][]string{"D1": {"tests/a.py::test_foo[param1]"}}}
		r, err := scoreAdjudicated(pyPlan("tests/a.py :: test_foo[param2]"), pyKey, nil, &catch)
		if err != nil {
			t.Fatal(err)
		}
		if r.Found != 0 || len(r.Settled) != 0 || r.PendingAdjudication != 1 {
			t.Fatalf("found = %d settled = %+v pending = %d, want nothing linked and the row pending", r.Found, r.Settled, r.PendingAdjudication)
		}
	})
}

// A pinning cell that names a test in a different file than the one the catch check recorded as
// catching the defect does not link: the pytest catch records path::test, so the file disambiguates
// two tests that share a name. The cell names tests/b.py's test_foo; only tests/a.py's caught D1.
func TestPinningCellNamingAnotherFilesTestDoesNotLink(t *testing.T) {
	pyKey := Key{ID: "py-file", Language: "python", Defects: []Defect{
		{ID: "D1", File: "src/a.py", Line: 3, Keywords: []string{"foo"}},
	}}
	plan := pinnedPlan("| F1 | `src/a.py:3` foo handling is wrong | M | No | free text | tests/b.py :: test_foo | Open |\n")
	catch := CatchResult{Checked: true, Caught: map[string]bool{"D1": true}, CaughtBy: map[string][]string{"D1": {"tests/a.py::test_foo"}}}
	r, err := scoreAdjudicated(plan, pyKey, nil, &catch)
	if err != nil {
		t.Fatal(err)
	}
	if r.Found != 0 || len(r.Settled) != 0 || r.PendingAdjudication != 1 {
		t.Fatalf("found = %d settled = %+v pending = %d, want nothing linked and the row pending: the cell names tests/b.py's test_foo, which caught nothing", r.Found, r.Settled, r.PendingAdjudication)
	}
}
