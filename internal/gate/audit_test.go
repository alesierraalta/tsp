package gate

import (
	"strings"
	"testing"
	"time"

	"github.com/alesierraalta/rdd-plus/internal/plan"
)

// The gate's first question is "was the discipline invoked at all". Its second is the one the
// operator kept having to ask by hand: the discipline ran, and stopped halfway, while the report
// read as complete.
func TestBuildAuditReasonNamesTheOwedLayers(t *testing.T) {
	reason := BuildAuditReason("docs/testing/test-plan.md",
		"layers swept: 1 of 5\n  assigned and never invoked: Security (appsec-adversarial-auditor)\n  assigned and never invoked: Persistence (database-persistence-testing)\nranked targets done: 3 of 7\n")
	for _, want := range []string{
		"docs/testing/test-plan.md",
		"Security (appsec-adversarial-auditor)",
		"layers swept: 1 of 5",
		"breadth",
	} {
		if !strings.Contains(reason, want) {
			t.Fatalf("reason missing %q:\n%s", want, reason)
		}
	}
	// It must ask for the honest sentence rather than silently pass judgement.
	if !strings.Contains(strings.ToLower(reason), "say") {
		t.Fatalf("the reason must ask for the limit to be stated:\n%s", reason)
	}
}

func TestAuditReasonOffersFeedbackWithoutDemandingIt(t *testing.T) {
	reason := BuildAuditReason("p.md", "layers swept: 2 of 5\n")
	low := strings.ToLower(reason)
	if !strings.Contains(low, "feedback") {
		t.Fatalf("the operator asked to be offered feedback:\n%s", reason)
	}
	// An offer with no command attached is not actionable: the operator cannot record the run.
	if !strings.Contains(reason, "rdd-plus feedback") {
		t.Fatalf("the offer must name the recording command:\n%s", reason)
	}
	for _, forbidden := range []string{"you must", "block", "refuse"} {
		if strings.Contains(low, forbidden) {
			t.Fatalf("this is a reminder, not a gate: %q in\n%s", forbidden, reason)
		}
	}
}

// The two questions are exclusive: a session that never invoked the discipline gets the first
// reminder, one that invoked it and left layers owed gets the audit, and a finished run gets
// neither.
func TestDecideAsksTheSecondQuestionWhenTheDisciplineRanAndStoppedHalfway(t *testing.T) {
	planned := "## Layer matrix\n\n| Layer | Skill | Scope | Status |\n|---|---|---|---|\n" +
		"| Security | `appsec-adversarial-auditor` | untrusted input | pending |\n" +
		"| Critical e2e journeys | `real-run-validation` | checkout | done |\n\n" +
		"## Ranked targets\n\n| Target | Verdict | Status |\n|---|---|---|\n| 1. token refresh | probe | done |\n"
	swept := strings.Replace(planned, "| untrusted input | pending |", "| untrusted input | done |", 1)
	invoked := stamped(auditStart, `{"name":"Skill","input":{"skill":"test-strategy"}}`)
	cases := []struct {
		name       string
		transcript string
		plan       string
		planErr    bool
		wantFire   bool
		wantAudit  bool
		wantOwner  bool
	}{
		{name: "never invoked", plan: planned, wantFire: true},
		{name: "invoked and halfway", transcript: invoked, plan: planned, wantAudit: true, wantOwner: true},
		// The operator asked to be offered feedback at the end of a run, not only when it went
		// badly: a clean run is the one worth grading before it becomes the habit.
		{name: "invoked and finished", transcript: invoked, plan: swept, wantAudit: true},
		{name: "invoked with no plan on disk", transcript: invoked, planErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := auditRepo()
			r.transcript = tc.transcript
			r.plan, r.planMissing = tc.plan, tc.planErr
			res := Decide(Input{TranscriptPath: "t"}, r.deps(auditNow))
			if res.Fire != tc.wantFire {
				t.Fatalf("fire = %v, want %v", res.Fire, tc.wantFire)
			}
			if res.Audit != tc.wantAudit {
				t.Fatalf("audit = %v, want %v (%s)", res.Audit, tc.wantAudit, res.Reason)
			}
			if tc.wantOwner && !strings.Contains(res.Reason, "appsec-adversarial-auditor") {
				t.Fatalf("the audit must name the owner:\n%s", res.Reason)
			}
			if tc.wantAudit && !strings.Contains(strings.ToLower(res.Reason), "feedback") {
				t.Fatalf("every audit offers feedback:\n%s", res.Reason)
			}
			if tc.wantAudit && !tc.wantOwner && strings.Contains(res.Reason, "never invoked") {
				t.Fatalf("a finished run must not be told it owes layers:\n%s", res.Reason)
			}
		})
	}
}

var auditNow = time.Date(2026, 9, 10, 12, 0, 0, 0, time.UTC)
var auditStart = auditNow.Add(-time.Hour)

func auditRepo() *fakeRepo {
	return &fakeRepo{
		root:   "/repo",
		status: porcelain(" M src/app.js"),
		files:  map[string]time.Time{"src/app.js": auditNow},
	}
}

// The operator line is built from the decision, never by counting phrases inside the report this
// package wrote. The prose here is the real one Gaps.Report() writes, colon and all: three unswept
// layers, and no structured decision behind them. Reading the text would print "3 layer(s) assigned
// and never invoked" for a Result that holds no such count.
func TestAuditLineReadsTheDecisionNotTheProse(t *testing.T) {
	gaps, err := plan.GapsIn("## Layer matrix\n\n| Layer | Skill | Scope | Status |\n|---|---|---|---|\n" +
		"| Security | `appsec-adversarial-auditor` | untrusted input | pending |\n" +
		"| Persistence | `database-persistence-testing` | schema | pending |\n" +
		"| Critical e2e journeys | `real-run-validation` | checkout | pending |\n")
	if err != nil {
		t.Fatalf("the fixture plan must read: %v", err)
	}
	res := Result{Audit: true, Reason: BuildAuditReason("docs/testing/test-plan.md", gaps.Report())}
	if line := auditLine(res); line != "rdd-plus: the testing plan owes nothing. Want feedback on this run?" {
		t.Fatalf("the line reads the decision, never the report text: %q", line)
	}
}

// Layers swept is not breadth covered: every layer here is done and one ranked target is not, so the
// run still owes and the operator line has to name the target instead of taking the all-clear.
func TestDecideAuditLineNamesPendingTargetsWhenNoLayerIsOwed(t *testing.T) {
	planned := "## Layer matrix\n\n| Layer | Skill | Scope | Status |\n|---|---|---|---|\n" +
		"| Security | `appsec-adversarial-auditor` | untrusted input | done |\n\n" +
		"## Ranked targets\n\n| Target | Verdict | Status |\n|---|---|---|\n" +
		"| 1. token refresh | probe | pending |\n"
	r := auditRepo()
	r.transcript = stamped(auditStart, `{"name":"Skill","input":{"skill":"test-strategy"}}`)
	r.plan = planned
	res := Decide(Input{TranscriptPath: "t"}, r.deps(auditNow))
	if !res.Audit {
		t.Fatalf("the discipline ran and left a target pending: %s", res.Reason)
	}
	line := auditLine(res)
	t.Logf("operator line: %s", line)
	if strings.Contains(line, "owes nothing") {
		t.Fatalf("targets are breadth owed: %q", line)
	}
	if !strings.Contains(line, "1 ranked target(s) still pending") {
		t.Fatalf("auditLine = %q, want the pending target named", line)
	}
}

// auditLine renders the decision, not its own prose. One line, always with the feedback offer, naming
// whichever half of the breadth is owed — both when both are.
func TestAuditLineNamesWhicheverHalfIsOwed(t *testing.T) {
	const offer = "Want feedback on this run?"
	cases := []struct {
		name    string
		res     Result
		want    string
		notWant string
	}{
		{name: "three layers owed", res: Result{Audit: true, Reason: "x", Owed: 3},
			want: "3 layer(s) assigned and never invoked"},
		{name: "one layer owed", res: Result{Audit: true, Reason: "x", Owed: 1},
			want: "1 layer(s) assigned and never invoked", notWant: "target(s)"},
		{name: "two targets pending", res: Result{Audit: true, Reason: "x", Pending: 2},
			want: "2 ranked target(s) still pending", notWant: "owes nothing"},
		{name: "both halves owed", res: Result{Audit: true, Reason: "x", Owed: 1, Pending: 2},
			want: "1 layer(s) assigned and never invoked, 2 ranked target(s) still pending"},
		{name: "a cut breadth table", res: Result{Audit: true, Reason: "x", Unreadable: 1},
			want: "1 breadth table(s) could not be read", notWant: "owes nothing"},
		{name: "no layer matrix", res: Result{Audit: true, Reason: "x", Unplanned: true},
			want: "the breadth sweep was never planned", notWant: "owes nothing"},
		{name: "nothing owed", res: Result{Audit: true, Reason: "x"}, want: "owes nothing"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			line := auditLine(tc.res)
			if !strings.Contains(line, tc.want) {
				t.Fatalf("auditLine = %q, want %q", line, tc.want)
			}
			if tc.notWant != "" && strings.Contains(line, tc.notWant) {
				t.Fatalf("auditLine = %q, must not name %q", line, tc.notWant)
			}
			if !strings.Contains(line, offer) {
				t.Fatalf("the offer rides on every line: %q", line)
			}
			if strings.Contains(line, "\n") {
				t.Fatalf("the operator line is one line: %q", line)
			}
		})
	}
}

// The counts come from the plan, not from parsing the report twice: the audit that reaches Decide has
// to carry what GapsIn found, and the reason it carries is the line-anchored report, so this test
// cannot pass vacuously against the prose-counting shape it replaces.
func TestDecideCarriesTheOwedCountsIntoTheAudit(t *testing.T) {
	planned := "## Layer matrix\n\n| Layer | Skill | Scope | Status |\n|---|---|---|---|\n" +
		"| Security | `appsec-adversarial-auditor` | untrusted input | pending |\n\n" +
		"## Ranked targets\n\n| Target | Verdict | Status |\n|---|---|---|\n" +
		"| 1. token refresh | probe | pending |\n" +
		"| 2. slug rendering | probe | pending |\n"
	r := auditRepo()
	r.transcript = stamped(auditStart, `{"name":"Skill","input":{"skill":"test-strategy"}}`)
	r.plan = planned
	res := Decide(Input{TranscriptPath: "t"}, r.deps(auditNow))
	if !res.Audit {
		t.Fatalf("the discipline ran and left breadth owed: %s", res.Reason)
	}
	if res.Owed != 1 || res.Pending != 2 {
		t.Fatalf("owed = %d, pending = %d, want 1 layer and 2 targets", res.Owed, res.Pending)
	}
	if !strings.Contains(res.Reason, "assigned and never invoked") || !strings.Contains(res.Reason, "(line ") {
		t.Fatalf("the reason must be the line-anchored report, or this test proves nothing:\n%s", res.Reason)
	}
	line := auditLine(res)
	t.Logf("operator line: %s", line)
	for _, want := range []string{"1 layer(s) assigned and never invoked", "2 ranked target(s) still pending"} {
		if !strings.Contains(line, want) {
			t.Fatalf("auditLine = %q, want %q", line, want)
		}
	}
}

// Any() is also true for a cut breadth table and for a plan that never carried a layer matrix, and
// neither raises Owed or Pending: reading only those two is how a run whose only owed signal was
// unreadable still told its operator the plan owes nothing. A finished plan carries no counts at all.
func TestDecideNamesWhatItCouldNotReadOrPlan(t *testing.T) {
	r := auditRepo()
	r.transcript = stamped(auditStart, `{"name":"Skill","input":{"skill":"test-strategy"}}`)
	r.plan = "## Layer matrix\n\n| Layer | Skill | Scope | Status |\n|---|---|---|---|\n" +
		"| Security | `appsec-adversarial-auditor` | x | done |\n" +
		"a sentence that closes the table\n" +
		"| Persistence | `database-persistence-testing` | x | done |\n"
	res := Decide(Input{TranscriptPath: "t"}, r.deps(auditNow))
	if !res.Audit || res.Unreadable != 1 || !strings.Contains(res.Reason, "Layer matrix") {
		t.Fatalf("audit = %v, unreadable = %d, the reason must name the unreadable table:\n%s", res.Audit, res.Unreadable, res.Reason)
	}
	if line := auditLine(res); strings.Contains(line, "owes nothing") {
		t.Fatalf("an unreadable table is not nothing owed: %q", line)
	}
	// A plan that never carried a layer matrix is the same false all-clear, reached the same way.
	r.plan = "## Ranked targets\n\n| Target | Verdict | Status |\n|---|---|---|\n| 1. token refresh | probe | done |\n"
	done := Decide(Input{TranscriptPath: "t"}, r.deps(auditNow))
	if !done.Audit || !done.Unplanned || strings.Contains(auditLine(done), "owes nothing") {
		t.Fatalf("a plan with no layer matrix must not read as nothing owed: %s", done.Reason)
	}
	// A plan that swept everything carries zero counts, and says so.
	r.plan = "## Layer matrix\n\n| Layer | Skill | Scope | Status |\n|---|---|---|---|\n" +
		"| Security | `appsec-adversarial-auditor` | untrusted input | done |\n\n" +
		"## Ranked targets\n\n| Target | Verdict | Status |\n|---|---|---|\n" +
		"| 1. token refresh | probe | done |\n"
	finished := Decide(Input{TranscriptPath: "t"}, r.deps(auditNow))
	if !finished.Audit || finished.Owed != 0 || finished.Pending != 0 || finished.Unreadable != 0 || finished.Unplanned {
		t.Fatalf("a finished plan carries no counts: audit = %v, owed = %d, pending = %d, unreadable = %d, unplanned = %v",
			finished.Audit, finished.Owed, finished.Pending, finished.Unreadable, finished.Unplanned)
	}
	if line := auditLine(finished); !strings.Contains(line, "owes nothing") {
		t.Fatalf("a finished run says so: %q", line)
	}
}
