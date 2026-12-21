package plan

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	diagFindingsHeader = "## Findings\n\n" +
		"| Id | Finding (path:line, one line) | Severity (consequence class) | Data safe? | Evidence id | Pinning test (suite path :: test name) | Status | Verdict by / date | Reason | Cited-files fingerprint at verdict | Causality (`introduced` / `pre-existing` / `unknown`) | Reproduction |\n" +
		"|---|---|---|---|---|---|---|---|---|---|---|---|\n"
	diagSectionHeader = "\n## Pre-existing diagnostics\n\n" +
		"| Finding id | Root cause | Prior TSP check | Prior TSP evidence | Issue decision | Issue evidence | Evidence id | Backing |\n" +
		"|---|---|---|---|---|---|---|---|\n"
	diagLedgerSection = "\n## Evidence ledger\n\n" +
		"| Id | Claim | Executed | Admit | Inputs and parameters | Observed | Digest | Normalize | Mode | Mutate | Expect | Mutation or negative control → result | Reproduction | Label (`observado` / `razonado`, literal) |\n" +
		"|---|---|---|---|---|---|---|---|---|---|---|---|---|---|\n" +
		"| E1 | reproduces on base | `go test ./pkg` on main | go test ./pkg | main HEAD | fails with nil panic | sha256:7eada7a897497315d39d2541f5058a9631e80828245781b3c9c96205d9d759ed | | host | | | base fails identically | go test ./pkg | observado |\n"
	diagLayerMatrix = "\n## Layer matrix\n\n" +
		"| Layer | Skill | Scope | Status | Run |\n" +
		"|---|---|---|---|---|\n" +
		"| Security | `appsec-adversarial-auditor` | auth | done |  |\n"
)

func diagPlanDoc(findingsRows, diagSection string) string {
	return "# Test plan\n\n" +
		diagFindingsHeader + findingsRows +
		diagSection +
		diagLedgerSection +
		diagLayerMatrix
}

func validDiagnostic() Diagnostic {
	return Diagnostic{
		Finding:          "F1",
		RootCause:        "commit abc1234 reads nil map when config omits defaults",
		PriorTSP:         "unseen-change",
		PriorTSPEvidence: "commit abc1234 landed after prior TSP fingerprint 1111aaaa in INDEX.tsv",
		IssueDecision:    "create-issue",
		IssueEvidence:    "gh issue list --state all --search 'nil map config' returned 0 matches",
		Evidence:         "E1",
		Backing:          "git blame pkg/cfg.go:18 -> abc1234; fails on base main",
	}
}

func writeDiagPlan(t *testing.T, findingsRows, diagSection string) (string, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "plan.md")
	doc := diagPlanDoc(findingsRows, diagSection)
	if err := os.WriteFile(p, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	return p, doc
}

func TestAddDiagnosticAppendsValidRowAndPassesCheckAndGaps(t *testing.T) {
	priorValues := []string{"unseen-change", "not-in-prior-run", "no-prior-run", "already-known"}
	issueValues := []string{"create-issue", "already-tracked", "wontfix", "not-an-issue"}

	for i := range priorValues {
		t.Run(priorValues[i]+"/"+issueValues[i], func(t *testing.T) {
			p, doc := writeDiagPlan(t,
				"| F1 | `pkg/cfg.go:18` nil map panic | visible error | yes | E1 | - | open | t / 2026-12-21 | fails on base | - | pre-existing | go test ./pkg |\n",
				diagSectionHeader,
			)

			// Before add-diagnostic: CheckDocument passes, but Gaps and CheckChange(--base) fail closed.
			if problems := CheckDocument(doc); len(problems) != 0 {
				t.Fatalf("CheckDocument before add-diagnostic must stay compatible: %v", problems)
			}
			gBefore, err := GapsInFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if !gBefore.Any() || len(gBefore.PreExistingOwed) != 1 || !strings.Contains(gBefore.Report(), "F1") {
				t.Fatalf("Gaps before add-diagnostic must fail closed on F1: %+v\n%s", gBefore, gBefore.Report())
			}
			changeProblems, err := CheckChange(p, "main")
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(strings.Join(changeProblems, "\n"), "F1") {
				t.Fatalf("CheckChange(--base) before add-diagnostic must refuse F1: %v", changeProblems)
			}

			d := validDiagnostic()
			d.PriorTSP = priorValues[i]
			d.IssueDecision = issueValues[i]
			line, err := AddDiagnostic(p, d)
			if err != nil {
				t.Fatalf("AddDiagnostic failed: %v", err)
			}
			if line < 1 {
				t.Fatalf("AddDiagnostic returned invalid line %d", line)
			}

			raw, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if problems := CheckDocument(string(raw)); len(problems) != 0 {
				t.Fatalf("CheckDocument rejected row written by AddDiagnostic: %v", problems)
			}
			gAfter, err := GapsInFile(p)
			if err != nil {
				t.Fatal(err)
			}
			if gAfter.Any() || len(gAfter.PreExistingOwed) != 0 {
				t.Fatalf("Gaps after AddDiagnostic must clear PreExistingOwed: %+v\n%s", gAfter, gAfter.Report())
			}
			changeAfter, err := CheckChange(p, "main")
			if err != nil {
				t.Fatal(err)
			}
			if len(changeAfter) != 0 {
				t.Fatalf("CheckChange(--base) after AddDiagnostic rejected plan: %v", changeAfter)
			}
		})
	}
}

func TestAddDiagnosticCreatesSectionWhenAbsentOnLegacyPlan(t *testing.T) {
	p := filepath.Join(t.TempDir(), "plan.md")
	doc := diagPlanDoc(
		"| F1 | `pkg/cfg.go:18` nil map panic | visible error | yes | E1 | - | open | t / 2026-12-21 | fails on base | - | pre-existing | go test ./pkg |\n",
		"",
	)
	if err := os.WriteFile(p, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	line, err := AddDiagnostic(p, validDiagnostic())
	if err != nil {
		t.Fatalf("AddDiagnostic on legacy plan without section failed: %v", err)
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, "## Pre-existing diagnostics") {
		t.Fatalf("AddDiagnostic did not create ## Pre-existing diagnostics:\n%s", text)
	}
	lines := strings.Split(text, "\n")
	if line < 1 || line > len(lines) || !strings.Contains(lines[line-1], "| F1 |") {
		t.Fatalf("returned line %d does not point to F1 row:\n%s", line, text)
	}
	if problems := CheckDocument(text); len(problems) != 0 {
		t.Fatalf("CheckDocument rejected auto-created section: %v", problems)
	}
	g, err := GapsIn(text)
	if err != nil {
		t.Fatal(err)
	}
	if g.Any() {
		t.Fatalf("GapsIn still owed after auto-created section: %s", g.Report())
	}
}

func TestAddDiagnosticRefusesInvalidValuesAsUsageWithoutChangingPlan(t *testing.T) {
	p, doc := writeDiagPlan(t,
		"| F1 | `pkg/cfg.go:18` nil map panic | visible error | yes | E1 | - | open | t / 2026-12-21 | fails on base | - | pre-existing | go test ./pkg |\n",
		diagSectionHeader,
	)

	mutate := func(fn func(*Diagnostic)) Diagnostic {
		d := validDiagnostic()
		fn(&d)
		return d
	}

	cases := []struct {
		name string
		diag Diagnostic
		want string
	}{
		{"newline in root cause", mutate(func(d *Diagnostic) { d.RootCause = "line1\nline2" }), "newline"},
		{"newline in backing", mutate(func(d *Diagnostic) { d.Backing = "a\rb" }), "newline"},
		{"empty finding", mutate(func(d *Diagnostic) { d.Finding = "" }), "--finding"},
		{"placeholder finding", mutate(func(d *Diagnostic) { d.Finding = "-" }), "--finding"},
		{"placeholder root cause dash", mutate(func(d *Diagnostic) { d.RootCause = "-" }), "--root-cause"},
		{"placeholder root cause em-dash", mutate(func(d *Diagnostic) { d.RootCause = "—" }), "--root-cause"},
		{"placeholder root cause TBD", mutate(func(d *Diagnostic) { d.RootCause = "TBD" }), "--root-cause"},
		{"placeholder root cause TODO", mutate(func(d *Diagnostic) { d.RootCause = "TODO" }), "--root-cause"},
		{"placeholder root cause N/A", mutate(func(d *Diagnostic) { d.RootCause = "N/A" }), "--root-cause"},
		{"placeholder root cause NA", mutate(func(d *Diagnostic) { d.RootCause = "na" }), "--root-cause"},
		{"placeholder root cause none", mutate(func(d *Diagnostic) { d.RootCause = "none" }), "--root-cause"},
		{"placeholder root cause unknown", mutate(func(d *Diagnostic) { d.RootCause = "unknown" }), "--root-cause"},
		{"placeholder root cause revisado", mutate(func(d *Diagnostic) { d.RootCause = "revisado" }), "--root-cause"},
		{"bare pre-existing root cause", mutate(func(d *Diagnostic) { d.RootCause = "pre-existing" }), "pre-existing"},
		{"bare preexistente root cause", mutate(func(d *Diagnostic) { d.RootCause = "preexistente" }), "pre-existing"},
		{"bare base-only root cause", mutate(func(d *Diagnostic) { d.RootCause = "base-only" }), "pre-existing"},
		{"backtick bare pre-existing root cause", mutate(func(d *Diagnostic) { d.RootCause = "`Pre-Existing`" }), "pre-existing"},
		{"invalid prior-tsp status", mutate(func(d *Diagnostic) { d.PriorTSP = "maybe" }), "unseen-change"},
		{"placeholder prior-tsp-evidence", mutate(func(d *Diagnostic) { d.PriorTSPEvidence = "TODO" }), "--prior-tsp-evidence"},
		{"invalid issue-decision", mutate(func(d *Diagnostic) { d.IssueDecision = "open-now" }), "create-issue"},
		{"placeholder issue-evidence", mutate(func(d *Diagnostic) { d.IssueEvidence = "revisado" }), "--issue-evidence"},
		{"placeholder backing", mutate(func(d *Diagnostic) { d.Backing = "unknown" }), "--backing"},
		{"empty evidence", mutate(func(d *Diagnostic) { d.Evidence = "" }), "--evidence"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assertRefusedDiagnostic(t, p, doc, tc.diag, true, tc.want)
		})
	}
}

func assertRefusedDiagnostic(t *testing.T, p, doc string, d Diagnostic, wantUsage bool, wantSub string) {
	t.Helper()
	_, err := AddDiagnostic(p, d)
	if err == nil {
		t.Fatalf("expected error containing %q, got nil", wantSub)
	}
	if errors.Is(err, ErrUsage) != wantUsage {
		t.Fatalf("ErrUsage = %v, want %v (err=%v)", errors.Is(err, ErrUsage), wantUsage, err)
	}
	if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(wantSub)) {
		t.Fatalf("error = %q, want substring %q", err.Error(), wantSub)
	}
	got, _ := os.ReadFile(p)
	if string(got) != doc {
		t.Fatal("refused AddDiagnostic modified the plan")
	}
}

func TestAddDiagnosticRefusesPlanMismatchesWithoutChangingPlan(t *testing.T) {
	cases := []struct {
		name         string
		findingsRows string
		diagSection  string
		diag         Diagnostic
		want         string
	}{
		{
			name:         "missing finding",
			findingsRows: "| F1 | `pkg/cfg.go:18` nil map panic | visible error | yes | E1 | - | open | t / 2026-12-21 | fails on base | - | pre-existing | go test ./pkg |\n",
			diagSection:  diagSectionHeader,
			diag: func() Diagnostic {
				d := validDiagnostic()
				d.Finding = "F9"
				return d
			}(),
			want: "F9",
		},
		{
			name:         "non-pre-existing finding (introduced)",
			findingsRows: "| F1 | `pkg/cfg.go:18` nil map panic | visible error | yes | E1 | - | open | t / 2026-12-21 | fails on branch | - | introduced | go test ./pkg |\n",
			diagSection:  diagSectionHeader,
			diag:         validDiagnostic(),
			want:         "pre-existing",
		},
		{
			name:         "unknown evidence id",
			findingsRows: "| F1 | `pkg/cfg.go:18` nil map panic | visible error | yes | E1 | - | open | t / 2026-12-21 | fails on base | - | pre-existing | go test ./pkg |\n",
			diagSection:  diagSectionHeader,
			diag: func() Diagnostic {
				d := validDiagnostic()
				d.Evidence = "E9"
				return d
			}(),
			want: "E9",
		},
		{
			name:         "duplicate diagnostic for finding",
			findingsRows: "| F1 | `pkg/cfg.go:18` nil map panic | visible error | yes | E1 | - | open | t / 2026-12-21 | fails on base | - | pre-existing | go test ./pkg |\n",
			diagSection: diagSectionHeader +
				"| F1 | existing root cause | no-prior-run | no prior index | create-issue | gh issue list returned 0 | E1 | git blame pkg/cfg.go:18 |\n",
			diag: validDiagnostic(),
			want: "already",
		},
		{
			name:         "interrupted diagnostics table",
			findingsRows: "| F1 | `pkg/cfg.go:18` nil map panic | visible error | yes | E1 | - | open | t / 2026-12-21 | fails on base | - | pre-existing | go test ./pkg |\n",
			diagSection: diagSectionHeader +
				"| F2 | some cause | no-prior-run | no prior index | wontfix | documented | E1 | git blame |\n" +
				"stray line\n" +
				"| F3 | another cause | no-prior-run | no prior index | wontfix | documented | E1 | git blame |\n",
			diag: validDiagnostic(),
			want: "interrupted",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, doc := writeDiagPlan(t, tc.findingsRows, tc.diagSection)
			assertRefusedDiagnostic(t, p, doc, tc.diag, false, tc.want)
		})
	}
}

func TestCheckDocumentAndGapsValidatePreExistingDiagnosticRows(t *testing.T) {
	baseFinding := "| F1 | `pkg/cfg.go:18` nil map panic | visible error | yes | E1 | - | open | t / 2026-12-21 | fails on base | - | pre-existing | go test ./pkg |\n"

	cases := []struct {
		name         string
		findingsRows string
		diagSection  string
		wantSub      string
		wantGapsOwed bool
	}{
		{
			name:         "diagnostic cites missing finding",
			findingsRows: baseFinding,
			diagSection:  diagSectionHeader + "| F9 | real cause | no-prior-run | no prior plan | create-issue | 0 duplicates | E1 | git blame |\n",
			wantSub:      "not a row in Findings",
			wantGapsOwed: true,
		},
		{
			name:         "diagnostic cites introduced finding",
			findingsRows: "| F1 | `pkg/cfg.go:18` nil map panic | visible error | yes | E1 | - | open | t / 2026-12-21 | fails | - | introduced | go test ./pkg |\n",
			diagSection:  diagSectionHeader + "| F1 | real cause | no-prior-run | no prior plan | create-issue | 0 duplicates | E1 | git blame |\n",
			wantSub:      "pre-existing",
			wantGapsOwed: false,
		},
		{
			name:         "duplicate finding id in diagnostics",
			findingsRows: baseFinding,
			diagSection: diagSectionHeader +
				"| F1 | real cause 1 | no-prior-run | no prior plan | create-issue | 0 duplicates | E1 | git blame |\n" +
				"| F1 | real cause 2 | no-prior-run | no prior plan | create-issue | 0 duplicates | E1 | git blame |\n",
			wantSub:      "repeats line",
			wantGapsOwed: true,
		},
		{
			name:         "placeholder root cause",
			findingsRows: baseFinding,
			diagSection:  diagSectionHeader + "| F1 | TBD | no-prior-run | no prior plan | create-issue | 0 duplicates | E1 | git blame |\n",
			wantSub:      "Root cause",
			wantGapsOwed: true,
		},
		{
			name:         "bare pre-existing root cause",
			findingsRows: baseFinding,
			diagSection:  diagSectionHeader + "| F1 | pre-existing | no-prior-run | no prior plan | create-issue | 0 duplicates | E1 | git blame |\n",
			wantSub:      "Root cause",
			wantGapsOwed: true,
		},
		{
			name:         "invalid prior-tsp status",
			findingsRows: baseFinding,
			diagSection:  diagSectionHeader + "| F1 | real cause | guessed | checked git | create-issue | 0 duplicates | E1 | git blame |\n",
			wantSub:      "Prior TSP check",
			wantGapsOwed: true,
		},
		{
			name:         "placeholder prior-tsp evidence",
			findingsRows: baseFinding,
			diagSection:  diagSectionHeader + "| F1 | real cause | unseen-change | revisado | create-issue | 0 duplicates | E1 | git blame |\n",
			wantSub:      "Prior TSP evidence",
			wantGapsOwed: true,
		},
		{
			name:         "invalid issue decision",
			findingsRows: baseFinding,
			diagSection:  diagSectionHeader + "| F1 | real cause | unseen-change | commit abc after run | skip | no reason | E1 | git blame |\n",
			wantSub:      "Issue decision",
			wantGapsOwed: true,
		},
		{
			name:         "placeholder issue evidence",
			findingsRows: baseFinding,
			diagSection:  diagSectionHeader + "| F1 | real cause | unseen-change | commit abc after run | create-issue | N/A | E1 | git blame |\n",
			wantSub:      "Issue evidence",
			wantGapsOwed: true,
		},
		{
			name:         "unknown evidence id",
			findingsRows: baseFinding,
			diagSection:  diagSectionHeader + "| F1 | real cause | unseen-change | commit abc after run | create-issue | 0 duplicates | E99 | git blame |\n",
			wantSub:      "not a row in the Evidence ledger",
			wantGapsOwed: true,
		},
		{
			name:         "placeholder backing",
			findingsRows: baseFinding,
			diagSection:  diagSectionHeader + "| F1 | real cause | unseen-change | commit abc after run | create-issue | 0 duplicates | E1 | unknown |\n",
			wantSub:      "Backing",
			wantGapsOwed: true,
		},
		{
			name:         "interrupted diagnostics table",
			findingsRows: baseFinding,
			diagSection: diagSectionHeader +
				"| F1 | real cause | unseen-change | commit abc after run | create-issue | 0 duplicates | E1 | git blame |\n" +
				"interruption\n" +
				"| F2 | second | no-prior-run | none yet | wontfix | old | E1 | git blame |\n",
			wantSub:      "interrupted",
			wantGapsOwed: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := diagPlanDoc(tc.findingsRows, tc.diagSection)
			problems := CheckDocument(doc)
			joined := strings.Join(problems, "\n")
			if !strings.Contains(joined, tc.wantSub) {
				t.Fatalf("CheckDocument problems = %q, want substring %q", joined, tc.wantSub)
			}
			g, err := GapsIn(doc)
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantGapsOwed && !g.Any() {
				t.Fatalf("GapsIn must fail closed on invalid diagnostic row: %+v", g)
			}
		})
	}
}

func TestLegacyPlanWithoutPreExistingSectionOrFindingsStaysValid(t *testing.T) {
	doc := diagPlanDoc(
		"| F1 | `pkg/cfg.go:18` introduced bug | visible error | yes | E1 | - | open | t / 2026-12-21 | fails on branch | - | introduced | go test ./pkg |\n",
		"",
	)
	if problems := CheckDocument(doc); len(problems) != 0 {
		t.Fatalf("legacy plan rejected by CheckDocument: %v", problems)
	}
	g, err := GapsIn(doc)
	if err != nil {
		t.Fatal(err)
	}
	if g.Any() || len(g.PreExistingOwed) != 0 {
		t.Fatalf("legacy plan had unexpected gaps: %+v\n%s", g, g.Report())
	}
}

func TestAddFindingPreExistingWorksBeforeAddDiagnosticAndMultipleFindingsTrackSeparately(t *testing.T) {
	p := filepath.Join(t.TempDir(), "plan.md")
	doc := diagPlanDoc("", diagSectionHeader)
	if err := os.WriteFile(p, []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"F1", "F2"} {
		_, err := AddFinding(p, Finding{
			ID:        id,
			Location:  "pkg/cfg.go:18",
			Severity:  "visible error",
			DataSafe:  "yes",
			Evidence:  "E1",
			Status:    "open",
			VerdictBy: "t / 2026-12-21",
			Reason:    "reproduces on base",
			Causality: "pre-existing",
		})
		if err != nil {
			t.Fatalf("AddFinding %s failed before AddDiagnostic: %v", id, err)
		}
	}
	// Adding diagnostic for F1 must succeed even while F2 still lacks one.
	if _, err := AddDiagnostic(p, validDiagnostic()); err != nil {
		t.Fatalf("AddDiagnostic for F1 failed while F2 is still owed: %v", err)
	}
	g, err := GapsInFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !g.Any() || len(g.PreExistingOwed) != 1 || !strings.Contains(g.PreExistingOwed[0], "F2") {
		t.Fatalf("expected only F2 owed, got %+v", g.PreExistingOwed)
	}
	d2 := validDiagnostic()
	d2.Finding = "F2"
	if _, err := AddDiagnostic(p, d2); err != nil {
		t.Fatalf("AddDiagnostic for F2 failed: %v", err)
	}
	gAfter, err := GapsInFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if gAfter.Any() {
		t.Fatalf("expected zero gaps after both diagnostics recorded: %s", gAfter.Report())
	}
}
