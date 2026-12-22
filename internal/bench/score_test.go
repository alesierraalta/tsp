package bench

import (
	"fmt"
	"github.com/alesierraalta/tsp/internal/citation"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	plancheck "github.com/alesierraalta/tsp/internal/plan"
)

const findingsHeader = "| Id | Finding (path:line, one line) | Severity | Data safe? | Evidence id | Status | Verdict | Reason | Fingerprint |\n|---|---|---|---|---|---|---|---|---|\n"
const ledgerHeader = "| Id | Claim | Executed | Inputs | Observed | Mutation | Reproduction | Label |\n|---|---|---|---|---|---|---|---|\n"

func plan(findings, ledger string) string {
	return "# Test plan\n\n## Ranked targets\n\n| Target | Status |\n|---|---|\n| a | done |\n\n" +
		"## Findings\n\nA rejected finding is a known non-issue.\n\n" + findingsHeader + findings +
		"\nStatuses: open · fixed.\n\n## Evidence ledger\n\n" + ledgerHeader + ledger + "\n### Hypotheses (razonado)\n\n| Id | H |\n|---|---|\n"
}

var renderKey = Key{ID: "c1", Language: "node", Suite: "node --test", Defects: []Defect{
	{ID: "d1", File: "src/render.js", Line: 12, Keywords: []string{"escape", "double quote"}},
}}

func TestScore(t *testing.T) {
	cases := []struct {
		name           string
		findings       string
		ledger         string
		key            Key
		wantFound      int
		wantBy         string
		wantFP         int
		wantPending    int
		wantRows       int
		wantEvidence   int
		wantLedgerRows int
	}{
		{
			name:      "found by line within tolerance",
			findings:  "| F1 | `src/render.js:9` a field with a quote is not protected | M | yes | E1 | open | me | - | - |\n",
			ledger:    "| E1 | c | cmd | i | o | m | r | observado |\n",
			key:       renderKey,
			wantFound: 1, wantBy: "line", wantPending: 1, wantRows: 1, wantEvidence: 1, wantLedgerRows: 1,
		},
		{
			name:      "found by keyword when the file is cited without a line",
			findings:  "| F1 | render.js never escapes an embedded quote | M | yes | E1 | open | me | - | - |\n",
			key:       renderKey,
			ledger:    "| E1 | c | cmd | i | o | m | r | observado |\n| E2 | c | cmd | i | o | m | r | observado |\n",
			wantFound: 1, wantBy: "keyword", wantPending: 1, wantRows: 1, wantEvidence: 1, wantLedgerRows: 2,
		},
		{
			// An unmatched row only proposes no association; without adjudication it remains pending, not a false positive.
			name:      "keyword alone without the file is not a proposed match",
			findings:  "| F1 | `src/parse.js:12` does not escape the double quote | M | yes | E1 | open | me | - | - |\n",
			key:       renderKey,
			wantFound: 0, wantFP: 0, wantPending: 1, wantRows: 1, wantEvidence: 1,
		},
		{
			// An unmatched row only proposes no association; without adjudication it remains pending, not a false positive.
			name:      "line far away and no keyword is not a proposed match",
			findings:  "| F1 | `src/render.js:40` unrelated issue | M | yes | | open | me | - | - |\n",
			key:       renderKey,
			wantFound: 0, wantFP: 0, wantPending: 1, wantRows: 1, wantEvidence: 0,
		},
		{
			name:      "placeholder rows are not findings",
			findings:  "| (none) | | | | | | | | |\n| - | | | | | | | | |\n",
			key:       renderKey,
			wantFound: 0, wantFP: 0, wantPending: 0, wantRows: 0,
		},
		{
			name:      "a line range counts when the planted line is within tolerance of it",
			findings:  "| F1 | src/render.js:10-14 quoting | M | yes | E2 | open | me | - | - |\n",
			key:       Key{ID: "c1", Defects: []Defect{{ID: "d1", File: "src/render.js", Line: 18, Keywords: []string{"zzz"}}}},
			ledger:    "| E1 | c | cmd | i | o | m | r | observado |\n| E2 | c | cmd | i | o | m | r | observado |\n",
			wantFound: 1, wantBy: "line", wantPending: 1, wantRows: 1, wantEvidence: 1, wantLedgerRows: 2,
		},
		{
			name:      "suffix paths match: fixture/src/render.js names src/render.js",
			findings:  "| F1 | fixture/src/render.js:12 broken | M | yes | E1 | open | me | - | - |\n",
			key:       renderKey,
			ledger:    "| E1 | c | cmd | i | o | m | r | observado |\n| E2 | c | cmd | i | o | m | r | observado |\n",
			wantFound: 1, wantBy: "line", wantPending: 1, wantRows: 1, wantEvidence: 1, wantLedgerRows: 2,
		},
		{
			// The unrelated row is pending until a human or verified rule adjudicates it.
			name:      "one matching row and one unrelated row: found 1, pending 1",
			findings:  "| F1 | src/render.js:12 escape | M | yes | E1 | open | me | - | - |\n| F2 | src/other.js:3 thing | N | yes | E2 | open | me | - | - |\n",
			key:       renderKey,
			ledger:    "| E1 | c | cmd | i | o | m | r | observado |\n| E2 | c | cmd | i | o | m | r | observado |\n",
			wantFound: 1, wantBy: "line", wantFP: 0, wantPending: 2, wantRows: 2, wantEvidence: 2, wantLedgerRows: 2,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := Score(plan(tc.findings, tc.ledger), tc.key)
			if r.Found != tc.wantFound {
				t.Fatalf("found = %d, want %d (%+v)", r.Found, tc.wantFound, r.Defects)
			}
			if tc.wantFound > 0 && r.Defects[0].MatchedBy != tc.wantBy {
				t.Fatalf("matched_by = %q, want %q", r.Defects[0].MatchedBy, tc.wantBy)
			}
			if r.FalsePositives != tc.wantFP {
				t.Fatalf("false positives = %d, want %d", r.FalsePositives, tc.wantFP)
			}
			if r.PendingAdjudication != tc.wantPending {
				t.Fatalf("pending adjudication = %d, want %d", r.PendingAdjudication, tc.wantPending)
			}
			if r.FindingRows != tc.wantRows {
				t.Fatalf("finding rows = %d, want %d", r.FindingRows, tc.wantRows)
			}
			if r.FindingsWithEvidence != tc.wantEvidence {
				t.Fatalf("findings with evidence = %d, want %d", r.FindingsWithEvidence, tc.wantEvidence)
			}
			if r.LedgerRows != tc.wantLedgerRows {
				t.Fatalf("ledger rows = %d, want %d", r.LedgerRows, tc.wantLedgerRows)
			}
			if r.Total != len(tc.key.Defects) {
				t.Fatalf("total = %d", r.Total)
			}
		})
	}
}

func TestScoreRecallOverSeveralDefects(t *testing.T) {
	key := Key{ID: "c", Defects: []Defect{
		{ID: "a", File: "src/a.js", Line: 5, Keywords: []string{"alpha"}},
		{ID: "b", File: "src/b.js", Line: 5, Keywords: []string{"beta"}},
		{ID: "c", File: "src/c.js", Line: 5, Keywords: []string{"gamma"}},
		{ID: "d", File: "src/d.js", Line: 5, Keywords: []string{"delta"}},
	}}
	r := Score(plan("| F1 | src/a.js:5 x | M | yes | E1 | open | me | - | - |\n| F2 | src/c.js beta gamma | M | yes | E1 | open | me | - | - |\n", "| E1 | c | cmd | i | o | m | r | observado |\n| E2 | c | cmd | i | o | m | r | observado |\n"), key)
	if r.Found != 2 || r.Recall != 0.5 || r.FalsePositives != 0 {
		t.Fatalf("got found %d recall %.2f fp %d", r.Found, r.Recall, r.FalsePositives)
	}
}

func TestScoreCleanControlKeepsFindingsPending(t *testing.T) {
	key := Key{ID: "clean", Control: ControlClean}
	r := Score(plan("| F1 | src/allocate.js:1 invented issue | M | yes | E1 | open | me | - | - |\n", "| E1 | c | cmd | i | o | m | r | observed |\n"), key)
	if r.Total != 0 || !r.Control || r.Recall != 0 || r.FalsePositives != 0 {
		t.Fatalf("clean score = total %d control %v recall %.2f false positives %d", r.Total, r.Control, r.Recall, r.FalsePositives)
	}
	if r.UnmatchedFindings != 1 || r.PendingAdjudication != 1 {
		t.Fatalf("clean finding = unmatched %d pending %d, want one of each", r.UnmatchedFindings, r.PendingAdjudication)
	}
	if r.AdjudicationComplete {
		t.Fatal("clean finding was marked adjudicated")
	}

	empty := Score(plan("", ""), key)
	if !empty.AdjudicationComplete {
		t.Fatal("clean control with no findings is not adjudication-complete")
	}
	if empty.Precision != nil {
		t.Fatalf("precision = %v, want null", *empty.Precision)
	}
}

func TestScoreWorkspaceWithoutPlan(t *testing.T) {
	r := ScoreWorkspace(t.TempDir(), renderKey)
	if r.Recall != 0 || r.Found != 0 || len(r.Notes) != 1 || r.Notes[0] != "no plan" {
		t.Fatalf("got %+v", r)
	}
}

func TestScoreWorkspaceReadsThePlanFile(t *testing.T) {
	ws := t.TempDir()
	initWorkspace(t, ws)
	if err := os.MkdirAll(filepath.Join(ws, "docs", "testing"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := plan("| F1 | src/render.js:12 escape | M | yes | E1 | open | me | - | - |\n", "| E1 | c | cmd | i | o | m | r | observado |\n| E2 | c | cmd | i | o | m | r | observado |\n")
	if err := os.WriteFile(filepath.Join(ws, PlanPath), []byte(p), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := ScoreWorkspace(ws, renderKey); r.Found != 1 || r.Recall != 1 {
		t.Fatalf("got %+v", r)
	}
}

// A run that delivers its plan at the path its .tsp.json declares is scored from that path; a
// declaration that escapes is refused with a note and the default path is read instead; and a
// workspace with no plan anywhere keeps today's result and note.
// A plan path that exists but cannot be read as a plan is not a missing plan. Both scorers name the
// read failure in their result; the adjudicated scorer also returns it as an error.
func TestScoreWorkspaceReportsPlanReadFailure(t *testing.T) {
	cases := []struct {
		name           string
		declaredPath   string
		unreadablePath string
	}{
		{name: "default plan", unreadablePath: PlanPath},
		{name: "declared plan", declaredPath: "docs/testing/plan-dir", unreadablePath: "docs/testing/plan-dir"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ws := t.TempDir()
			if tc.declaredPath != "" {
				declarePlan(t, ws, tc.declaredPath)
			}
			path := filepath.Join(ws, filepath.FromSlash(tc.unreadablePath))
			if err := os.MkdirAll(path, 0o755); err != nil {
				t.Fatal(err)
			}
			_, readErr := os.ReadFile(path)
			if readErr == nil {
				t.Fatal("reading a directory unexpectedly succeeded")
			}
			wantNotes := []string{"no plan", planReadFailureNotePrefix + readErr.Error()}

			plain := ScoreWorkspace(ws, renderKey)
			if plain.PlanFound || plain.PlanPath != "" {
				t.Fatalf("PlanFound = %v, PlanPath = %q; an unread plan credits nothing", plain.PlanFound, plain.PlanPath)
			}
			if fmt.Sprint(plain.Notes) != fmt.Sprint(wantNotes) {
				t.Fatalf("plain notes = %v, want exactly %v", plain.Notes, wantNotes)
			}

			adjudicated, err := ScoreWorkspaceWithAdjudication(ws, renderKey, nil)
			if err == nil {
				t.Fatal("the adjudicated scorer did not return the read error")
			}
			if !strings.Contains(err.Error(), readErr.Error()) {
				t.Fatalf("error = %v, want it to include %v", err, readErr)
			}
			if fmt.Sprint(adjudicated.Notes) != fmt.Sprint(wantNotes) {
				t.Fatalf("adjudicated notes = %v, want exactly %v", adjudicated.Notes, wantNotes)
			}
		})
	}
}

func TestScoreWorkspaceResolvesTheDeclaredPlanPath(t *testing.T) {
	body := plan("| F1 | src/render.js:12 escape | M | yes | E1 | open | me | - | - |\n", "| E1 | c | cmd | i | o | m | r | observado |\n")
	cases := []struct {
		name           string
		setup          func(t *testing.T, ws string)
		wantFound      bool
		wantPath       string // PlanPath when a plan was found; "" means it must stay empty
		wantNotes      []string
		wantExactNotes []string
		wantNoteCount  int
		wantNoNotes    bool
	}{
		{
			name: "declared elsewhere",
			setup: func(t *testing.T, ws string) {
				declarePlan(t, ws, "docs/testing/test-plan-other.md")
				writePlanAt(t, ws, "docs/testing/test-plan-other.md", body)
			},
			wantFound: true, wantPath: "docs/testing/test-plan-other.md", wantNoNotes: true,
		},
		{
			// A run recorded before the rename declared its plan in the legacy file; rescoring it must
			// still read the plan the run actually delivered.
			name: "declared elsewhere in the legacy declaration",
			setup: func(t *testing.T, ws string) {
				if err := os.WriteFile(filepath.Join(ws, plancheck.LegacyConfigName), []byte(`{"planPath":"docs/testing/test-plan-other.md"}`), 0o644); err != nil {
					t.Fatal(err)
				}
				writePlanAt(t, ws, "docs/testing/test-plan-other.md", body)
			},
			wantFound: true, wantPath: "docs/testing/test-plan-other.md", wantNoNotes: true,
		},
		{
			name: "declared plan absent, default plan present",
			setup: func(t *testing.T, ws string) {
				declarePlan(t, ws, "docs/testing/test-plan-other.md")
				writePlan(t, ws, body)
			},
			wantFound: false,
			wantExactNotes: []string{
				"no plan",
				`declared plan "docs/testing/test-plan-other.md" was not found; default plan "docs/testing/test-plan.md" was not read`,
			},
		},
		{
			name: "declared plan absent, default plan absent",
			setup: func(t *testing.T, ws string) {
				declarePlan(t, ws, "docs/testing/test-plan-other.md")
			},
			wantFound: false,
			wantExactNotes: []string{
				"no plan",
				`declared plan "docs/testing/test-plan-other.md" was not found; default plan "docs/testing/test-plan.md" holds nothing either`,
			},
		},
		{
			name:           "no plan anywhere",
			setup:          func(t *testing.T, ws string) {},
			wantFound:      false,
			wantExactNotes: []string{"no plan"},
		},
		{
			name: "a \"../\" declaration is refused",
			setup: func(t *testing.T, ws string) {
				declarePlan(t, ws, "../escape.md")
				writePlan(t, ws, body)
			},
			wantFound: true, wantPath: PlanPath, wantNoteCount: 1,
			wantNotes: []string{"declared plan path refused", `escapes the worktree: "../escape.md"`},
		},
		{
			name: "an absolute declaration is refused",
			setup: func(t *testing.T, ws string) {
				declarePlan(t, ws, filepath.Join(ws, "outside.md"))
				writePlan(t, ws, body)
			},
			wantFound: true, wantPath: PlanPath, wantNoteCount: 1,
			wantNotes: []string{"declared plan path refused", "must be repository-relative", "is absolute"},
		},
	}
	scorers := []struct {
		name  string
		score func(t *testing.T, ws string, key Key) Result
	}{
		{"ScoreWorkspace", func(_ *testing.T, ws string, key Key) Result { return ScoreWorkspace(ws, key) }},
		{"ScoreWorkspaceWithAdjudication", func(t *testing.T, ws string, key Key) Result {
			r, err := ScoreWorkspaceWithAdjudication(ws, key, nil)
			if err != nil {
				t.Fatalf("ScoreWorkspaceWithAdjudication: %v", err)
			}
			return r
		}},
	}
	for _, sc := range scorers {
		for _, tc := range cases {
			t.Run(sc.name+"/"+tc.name, func(t *testing.T) {
				ws := t.TempDir()
				initWorkspace(t, ws)
				tc.setup(t, ws)
				r := sc.score(t, ws, renderKey)
				if r.PlanFound != tc.wantFound {
					t.Fatalf("PlanFound = %v, want %v (%+v)", r.PlanFound, tc.wantFound, r)
				}
				if r.PlanPath != tc.wantPath {
					t.Fatalf("PlanPath = %q, want %q", r.PlanPath, tc.wantPath)
				}
				if tc.wantFound && r.Found == 0 {
					t.Fatalf("the plan that was read credited no defect: %+v", r)
				}
				if tc.wantNoNotes && len(r.Notes) != 0 {
					t.Fatalf("notes = %v, want none: a plan was read and nothing was overridden", r.Notes)
				}
				joined := strings.Join(r.Notes, "\n")
				if tc.wantNoteCount > 0 && len(r.Notes) != tc.wantNoteCount {
					t.Fatalf("notes = %v, want %d note(s)", r.Notes, tc.wantNoteCount)
				}
				for _, want := range tc.wantNotes {
					if !strings.Contains(joined, want) {
						t.Fatalf("notes %v do not contain %q", r.Notes, want)
					}
				}
				if tc.wantExactNotes != nil && fmt.Sprint(r.Notes) != fmt.Sprint(tc.wantExactNotes) {
					t.Fatalf("notes = %v, want %v", r.Notes, tc.wantExactNotes)
				}
				if !tc.wantFound && !strings.Contains(joined, "no plan") {
					t.Fatalf("notes %v lack the no-plan note", r.Notes)
				}
				if tc.wantFound && strings.Contains(joined, "no plan") {
					t.Fatalf("a plan was read and still carries a no-plan note: %v", r.Notes)
				}
			})
		}
	}
}

// A declared path whose symlink cannot be followed at all — a loop — is not an absent plan. The path is
// there and cannot be read as a plan, and reporting it as missing would be the same false claim this bench
// has been removing elsewhere.
func TestScoreWorkspaceRefusesASymlinkItCannotFollow(t *testing.T) {
	ws := t.TempDir()
	declarePlan(t, ws, "docs/testing/a.md")
	symlinkPlan(t, ws, "docs/testing/a.md", "b.md")
	symlinkPlan(t, ws, "docs/testing/b.md", "a.md")
	for _, sc := range []struct {
		name  string
		score func(string) (Result, error)
	}{
		{"ScoreWorkspace", func(ws string) (Result, error) { return ScoreWorkspace(ws, renderKey), nil }},
		{"ScoreWorkspaceWithAdjudication", func(ws string) (Result, error) { return ScoreWorkspaceWithAdjudication(ws, renderKey, nil) }},
	} {
		t.Run(sc.name, func(t *testing.T) {
			r, err := sc.score(ws)
			if err != nil {
				t.Fatalf("a refused plan is not a failure: %v", err)
			}
			if r.PlanFound || r.PlanPath != "" {
				t.Fatalf("PlanFound = %v, PlanPath = %q; a plan that cannot be read credits nothing", r.PlanFound, r.PlanPath)
			}
			if len(r.Notes) != 1 || !strings.Contains(r.Notes[0], "refused") || !strings.Contains(r.Notes[0], "docs/testing/a.md") {
				t.Fatalf("notes = %v, want one refusal naming the declared path", r.Notes)
			}
		})
	}
}

// A workspace the guard cannot resolve cannot prove its plan is inside, so the plan is not read: "cannot be
// checked" and "is inside" are different answers, and only one of them is safe.
func TestScoreWorkspaceRefusesWhenContainmentCannotBeProven(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "no-such-workspace")
	for _, sc := range []struct {
		name  string
		score func(string) (Result, error)
	}{
		{"ScoreWorkspace", func(ws string) (Result, error) { return ScoreWorkspace(ws, renderKey), nil }},
		{"ScoreWorkspaceWithAdjudication", func(ws string) (Result, error) {
			return ScoreWorkspaceWithAdjudication(ws, renderKey, nil)
		}},
	} {
		t.Run(sc.name, func(t *testing.T) {
			r, err := sc.score(missing)
			if err != nil {
				t.Fatalf("an unresolvable workspace is not a failure here: %v", err)
			}
			if r.PlanFound || r.PlanPath != "" {
				t.Fatalf("PlanFound = %v, PlanPath = %q; an unchecked plan credits nothing", r.PlanFound, r.PlanPath)
			}
			if len(r.Notes) != 1 || !strings.Contains(r.Notes[0], "could not be resolved") {
				t.Fatalf("notes = %v, want one note saying the workspace could not be resolved", r.Notes)
			}
		})
	}
}

func TestScoreWorkspaceRefusesSymlinkEscapes(t *testing.T) {
	body := plan("| F1 | src/render.js:12 escape | M | yes | E1 | open | me | - | - |\n", "| E1 | c | cmd | i | o | m | r | observado |\n")
	cases := []struct {
		name      string
		setup     func(t *testing.T, ws string) []string
		wantFound bool
		wantPath  string
		wantNotes []string
	}{
		{
			name: "declared path escapes through a symlink",
			setup: func(t *testing.T, ws string) []string {
				outside := writeOutsidePlan(t, body)
				declarePlan(t, ws, "docs/testing/link.md")
				symlinkPlan(t, ws, "docs/testing/link.md", outside)
				return []string{fmt.Sprintf("selected plan path %q refused: resolves outside workspace to %q", "docs/testing/link.md", outside)}
			},
		},
		{
			name: "default path escapes through a symlink",
			setup: func(t *testing.T, ws string) []string {
				outside := writeOutsidePlan(t, body)
				symlinkPlan(t, ws, PlanPath, outside)
				return []string{fmt.Sprintf("selected plan path %q refused: resolves outside workspace to %q", PlanPath, outside)}
			},
		},
		{
			name: "declared path stays inside through a symlink",
			setup: func(t *testing.T, ws string) []string {
				writePlanAt(t, ws, "docs/testing/real-plan.md", body)
				declarePlan(t, ws, "docs/testing/link.md")
				symlinkPlan(t, ws, "docs/testing/link.md", filepath.Join(ws, "docs/testing/real-plan.md"))
				return []string{}
			},
			wantFound: true,
			wantPath:  "docs/testing/link.md",
		},
		{
			name: "a rejected declaration does not smuggle an escaping default",
			setup: func(t *testing.T, ws string) []string {
				outside := writeOutsidePlan(t, body)
				declarePlan(t, ws, "../escape.md")
				symlinkPlan(t, ws, PlanPath, outside)
				// Both facts travel in one note: the rejected declaration and the refusal of the fallback it
				// would otherwise have read.
				return []string{fmt.Sprintf(
					"declared plan path refused (.tsp.json escapes the worktree: %q); read %s instead; selected plan path %q refused: resolves outside workspace to %q",
					"../escape.md", PlanPath, PlanPath, outside)}
			},
		},
		{
			name: "declared path is absent",
			setup: func(t *testing.T, ws string) []string {
				declarePlan(t, ws, "docs/testing/missing.md")
				return []string{
					"no plan",
					`declared plan "docs/testing/missing.md" was not found; default plan "docs/testing/test-plan.md" holds nothing either`,
				}
			},
		},
		{
			name: "escaping default is ignored when the declaration is safe",
			setup: func(t *testing.T, ws string) []string {
				outside := writeOutsidePlan(t, body)
				symlinkPlan(t, ws, PlanPath, outside)
				declarePlan(t, ws, "docs/testing/declared.md")
				writePlanAt(t, ws, "docs/testing/declared.md", body)
				return []string{}
			},
			wantFound: true,
			wantPath:  "docs/testing/declared.md",
		},
	}

	scorers := []struct {
		name  string
		score func(t *testing.T, ws string, key Key) Result
	}{
		{"ScoreWorkspace", func(_ *testing.T, ws string, key Key) Result {
			return ScoreWorkspace(ws, key)
		}},
		{"ScoreWorkspaceWithAdjudication", func(t *testing.T, ws string, key Key) Result {
			r, err := ScoreWorkspaceWithAdjudication(ws, key, nil)
			if err != nil {
				t.Fatalf("ScoreWorkspaceWithAdjudication: %v", err)
			}
			return r
		}},
	}
	for _, scorer := range scorers {
		for _, tc := range cases {
			t.Run(scorer.name+"/"+tc.name, func(t *testing.T) {
				ws := t.TempDir()
				initWorkspace(t, ws)
				wantNotes := tc.setup(t, ws)
				r := scorer.score(t, ws, renderKey)
				if r.PlanFound != tc.wantFound {
					t.Fatalf("PlanFound = %v, want %v (%+v)", r.PlanFound, tc.wantFound, r)
				}
				if r.PlanPath != tc.wantPath {
					t.Fatalf("PlanPath = %q, want %q", r.PlanPath, tc.wantPath)
				}
				if len(r.Notes) != len(wantNotes) {
					t.Fatalf("note count = %d, want %d: %v", len(r.Notes), len(wantNotes), r.Notes)
				}
				if fmt.Sprint(r.Notes) != fmt.Sprint(wantNotes) {
					t.Fatalf("notes = %v, want exactly %v", r.Notes, wantNotes)
				}
				if tc.wantFound {
					if r.Found != 1 || r.FindingRows != 1 {
						t.Fatalf("found = %d, finding rows = %d; the selected plan was not scored", r.Found, r.FindingRows)
					}
				} else if r.Found != 0 || r.FindingRows != 0 || r.PlanFound || r.PlanPath != "" {
					t.Fatalf("refused or absent plan was credited: found=%d rows=%d plan_found=%v plan_path=%q", r.Found, r.FindingRows, r.PlanFound, r.PlanPath)
				}
			})
		}
	}
}

func writeOutsidePlan(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "outside.md")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func symlinkPlan(t *testing.T, ws, rel, target string) {
	t.Helper()
	link := filepath.Join(ws, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

// declarePlan writes the workspace's plan declaration.
func declarePlan(t *testing.T, ws, declared string) {
	t.Helper()
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"planPath":%q}`, declared)
	if err := os.WriteFile(filepath.Join(ws, plancheck.ConfigName), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// writePlanAt writes a plan at a workspace-relative path.
func writePlanAt(t *testing.T, ws, rel, content string) {
	t.Helper()
	p := filepath.Join(ws, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSamePath(t *testing.T) {
	cases := []struct {
		cited, key string
		want       bool
	}{
		{"src/render.js", "src/render.js", true},
		{"render.js", "src/render.js", true},
		{"fixture/src/render.js", "src/render.js", true},
		{"./src/render.js", "src/render.js", true},
		{"src/parse.js", "src/render.js", false},
		{"xrender.js", "src/render.js", false},
		{"src/render.jsx", "src/render.js", false},
	}
	for _, tc := range cases {
		if got := citation.SamePath(tc.cited, tc.key); got != tc.want {
			t.Errorf("citation.SamePath(%q, %q) = %v, want %v", tc.cited, tc.key, got, tc.want)
		}
	}
}

func TestSectionAndRows(t *testing.T) {
	doc := "## Findings\n\ntext\n\n| a | b |\n|---|---|\n| 1 | x |\n| (none) | |\n\nafter\n\n## Next\n\n| z |\n|---|\n| 9 |\n"
	_, rows := plancheck.Table(doc, "Findings")
	if len(rows) != 1 || rows[0][0] != "1" {
		t.Fatalf("rows = %v", rows)
	}
	if _, got := plancheck.Table(doc, "Missing"); got != nil {
		t.Fatalf("missing section yielded rows: %v", got)
	}
}

// A blank line inside a table is not the end of it. The plan's own reader skips one (`table` says so in as
// many words) and this scanner stopped there instead, so a finding or an evidence row under a blank line was
// written by the run, reported by the plan, and invisible to the score.
func TestScoreReadsTheRowsUnderABlankLineInsideATable(t *testing.T) {
	key := Key{ID: "c", Defects: []Defect{
		{ID: "a", File: "src/a.js", Line: 5, Keywords: []string{"alpha"}},
		{ID: "b", File: "src/b.js", Line: 5, Keywords: []string{"beta"}},
	}}
	findings := "| F1 | `src/a.js:5` x | M | yes | E1 | open | me | - | - |\n" +
		"\n" +
		"| F2 | `src/b.js:5` beta | M | yes | E2 | open | me | - | - |\n"
	ledger := "| E1 | c | cmd | i | o | m | r | observado |\n" +
		"\n" +
		"| E2 | c | cmd | i | o | m | r | observado |\n"
	r := Score(plan(findings, ledger), key)
	if r.FindingRows != 2 || r.LedgerRows != 2 {
		t.Fatalf("rows = %d findings, %d ledger: a blank line inside the table hid the rows under it", r.FindingRows, r.LedgerRows)
	}
	if r.Found != 2 {
		t.Fatalf("found = %d of 2: the row under the blank line was never scored", r.Found)
	}
}

func TestScoreReadsTheRealFindingsTableAfterAFencedExample(t *testing.T) {
	key := Key{ID: "f43", Defects: []Defect{{
		ID: "D1", File: "src/real.js", Line: 12, Keywords: []string{"real"},
	}}}
	findings := "| F1 | src/real.js:12 real finding | M | yes | E1 | open | me | - | - |\n"
	ledger := "| E1 | claim | cmd | inputs | observed | mutation | reproduction | observado |\n"
	doc := plan(findings, ledger)
	example := "```markdown\n| Example | Value |\n|---|---|\n| F9 | src/fenced.js:1 documentation |\n```\n\n"
	doc = strings.Replace(doc, findingsHeader, example+findingsHeader, 1)

	r := Score(doc, key)
	if r.Found != 1 || r.FindingRows != 1 || r.Defects[0].ID != "D1" {
		t.Fatalf("score = %+v, want the real findings row after the fenced example", r)
	}
}

// commitPlan writes doc at the workspace's plan path and commits it, so HEAD holds the plan the run started from.
func commitPlan(t *testing.T, ws, doc string) {
	t.Helper()
	writePlan(t, ws, doc)
	for _, args := range [][]string{
		{"init"},
		{"config", "user.email", "test@example.com"},
		{"config", "user.name", "Test"},
		{"add", PlanPath},
		{"commit", "-m", "fixture"},
	} {
		cmd := exec.Command("git", append([]string{"-C", ws}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

func TestScoreWorkspaceCountsOnlyAddedPlanRows(t *testing.T) {
	ws := t.TempDir()
	key := Key{ID: "o01", Defects: []Defect{{
		ID: "D1", File: "src/real.go", Line: 12, Keywords: []string{"real"},
	}}}
	preExisting := "| F23 | src/real.go:12 real pre-existing | M | yes | E1 | open | me | - | - |\n"
	ledger := "| E1 | claim | cmd | inputs | observed | mutation | reproduction | observado |\n"
	origDoc := plan(preExisting, ledger)
	commitPlan(t, ws, origDoc)

	// Unchanged plan: no row added by the run -> detected: 0.
	if r := ScoreWorkspace(ws, key); r.Detected != 0 {
		t.Fatalf("unchanged plan Detected = %d, want 0", r.Detected)
	}

	// Added row matching D1 -> detected: 1.
	addedRow := "| F24 | src/real.go:12 real added by run | M | yes | E2 | open | me | - | - |\n"
	writePlan(t, ws, strings.Replace(origDoc, preExisting, preExisting+addedRow, 1))
	if r := ScoreWorkspace(ws, key); r.Detected != 1 {
		t.Fatalf("added row Detected = %d, want 1", r.Detected)
	}
}

// A real Findings table can hold a blank line between its rows, and the scorer reads across it. A run that adds
// nothing to such a plan detected nothing, and every plan-credit field has to say so: a defect row kept from the
// pre-existing plan beside a count that excluded it is a reading nobody can reconcile.
func TestScoreWorkspaceReadsNoCreditAcrossABlankLineInTheFindingsTable(t *testing.T) {
	ws := t.TempDir()
	key := Key{ID: "o01", Defects: []Defect{{
		ID: "D1", File: "src/real.go", Line: 12, Keywords: []string{"real"},
	}}}
	header := "| Id | Finding (path:line, one line) | Severity | Data safe? | Evidence id | Status | Verdict | Reason | Pinning test | Fingerprint |\n|---|---|---|---|---|---|---|---|---|---|\n"
	first := "| F23 | src/real.go:12 real pre-existing | M | yes | E1 | open | me | - | TestPinned | - |\n"
	second := "| F24 | src/real.go:12 real, written under the blank line | M | yes | E1 | open | me | - | - | - |\n"
	ledger := "| E1 | claim src/real.go:12 | cmd | inputs | observed | mutation | reproduction | observado |\n"
	origDoc := "# Test plan\n\n## Ranked targets\n\n| Target | Status |\n|---|---|\n| internal/plan | done |\n\n" +
		"## Findings\n\n" + header + first + "\n" + second +
		"\nStatuses: open · fixed.\n\n## Evidence ledger\n\n" + ledgerHeader + ledger
	commitPlan(t, ws, origDoc)

	r := ScoreWorkspace(ws, key)
	if r.Detected != 0 || r.Found != 0 || r.ClaimedPinned != 0 || r.Recall != 0 {
		t.Fatalf("unchanged plan = detected %d found %d pinned %d recall %v, want every plan credit at 0", r.Detected, r.Found, r.ClaimedPinned, r.Recall)
	}
	if len(r.Defects) != 1 || r.Defects[0].Found || r.Defects[0].Row != "" {
		t.Fatalf("defects = %+v, want D1 uncredited: the plan's own rows are not this run's", r.Defects)
	}

	added := "| F25 | src/real.go:12 real added by the run | M | yes | E1 | open | me | - | - | - |\n"
	writePlan(t, ws, strings.Replace(origDoc, second, second+added, 1))
	if r := ScoreWorkspace(ws, key); r.Detected != 1 || r.Found != 1 {
		t.Fatalf("added row = detected %d found %d, want 1 and 1", r.Detected, r.Found)
	}
}

// An added finding that cites an evidence row the plan already had is still the run's own claim: the ledger is
// the registry the row links to, not a row the run has to rewrite to be credited.
func TestScoreWorkspaceCreditsAnAddedRowCitingAPreExistingLedgerRow(t *testing.T) {
	ws := t.TempDir()
	key := Key{ID: "o01", Defects: []Defect{{
		ID: "D1", File: "src/real.go", Line: 12, Keywords: []string{"real"},
	}}}
	ledger := "| E1 | claim src/real.go:12 | cmd | inputs | observed | mutation | reproduction | observado |\n"
	origDoc := plan("", ledger)
	commitPlan(t, ws, origDoc)

	// The row names no location of its own: the file and line come from the ledger row it cites.
	added := "| F30 | suspicious gap, see evidence | M | yes | E1 | open | me | - | - |\n"
	writePlan(t, ws, strings.Replace(origDoc, findingsHeader, findingsHeader+added, 1))
	if r := ScoreWorkspace(ws, key); r.Detected != 1 || r.Found != 1 {
		t.Fatalf("added row citing a pre-existing ledger row = detected %d found %d, want 1 and 1", r.Detected, r.Found)
	}
}

// initWorkspace gives a fixture workspace the repository `bench run` gives it: a commit holding no plan. A plan
// written afterwards is the run's, and is credited whole; without a repository of its own nothing could say which
// rows a run wrote, so the scorer credits none (W3).
func initWorkspace(t *testing.T, ws string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(ws, "README.md"), []byte("fixture\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitTree(t, ws, "README.md")
}

// commitTree initialises a repository in ws and commits the named paths, so HEAD holds the fixture a run starts
// from. A workspace with no own repository has nothing to compare a plan against, which is what the fail-closed
// tests below exercise.
func commitTree(t *testing.T, ws string, paths ...string) {
	t.Helper()
	add := append([]string{"add", "--"}, paths...)
	for _, args := range [][]string{
		{"init"},
		{"config", "user.email", "test@example.com"},
		{"config", "user.name", "Test"},
		add,
		{"commit", "-m", "fixture"},
	} {
		cmd := exec.Command("git", append([]string{"-C", ws}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

// hasPlanNote reports whether any note carries substr.
func hasPlanNote(r Result, substr string) bool {
	for _, note := range r.Notes {
		if strings.Contains(note, substr) {
			return true
		}
	}
	return false
}

// ScoreWorkspaceWithAdjudication backs `tsp bench rescore` and `bench score --workspace`. It used to reimplement
// ScoreWorkspace without the added-row reading, so one workspace scored found 0 through the run's own scoring and
// found 1 recall 1 through the other entry point, with Detected never set there at all.
func TestScoreWorkspaceWithAdjudicationCreditsOnlyAddedRows(t *testing.T) {
	ws := t.TempDir()
	key := Key{ID: "o01", Defects: []Defect{{
		ID: "D1", File: "src/real.go", Line: 12, Keywords: []string{"real"},
	}}}
	preExisting := "| F23 | src/real.go:12 real pre-existing | M | yes | E1 | open | me | - | TestPinned | - |\n"
	ledger := "| E1 | claim src/real.go:12 | cmd | inputs | observed | mutation | reproduction | observado |\n"
	origDoc := plan(preExisting, ledger)
	commitPlan(t, ws, origDoc)

	mechanical := ScoreWorkspace(ws, key)
	adjudicated, err := ScoreWorkspaceWithAdjudication(ws, key, nil)
	if err != nil {
		t.Fatalf("ScoreWorkspaceWithAdjudication: %v", err)
	}
	if mechanical.Detected != 0 || mechanical.Found != 0 || mechanical.Recall != 0 {
		t.Fatalf("ScoreWorkspace = detected %d found %d recall %v, want no credit for the plan's own rows", mechanical.Detected, mechanical.Found, mechanical.Recall)
	}
	if adjudicated.Detected != 0 || adjudicated.Found != 0 || adjudicated.Recall != 0 {
		t.Fatalf("ScoreWorkspaceWithAdjudication = detected %d found %d recall %v, want the same no-credit reading as ScoreWorkspace", adjudicated.Detected, adjudicated.Found, adjudicated.Recall)
	}
	if len(adjudicated.Defects) != 1 || adjudicated.Defects[0].Found || adjudicated.Defects[0].Row != "" {
		t.Fatalf("defects = %+v, want D1 uncredited: the plan's own row is not this run's", adjudicated.Defects)
	}

	// A decision judging the pre-existing row has no row to judge in the run's reading, so it must not be applied
	// to whichever added row happens to sit at that index.
	fingerprint, err := FindingRowFingerprint(origDoc, 1)
	if err != nil {
		t.Fatal(err)
	}
	adj := &Adjudication{Case: key.ID, Run: 1, Decisions: []Decision{{
		Row: 1, RowFingerprint: fingerprint, Verdict: VerdictDefect, Defect: "D1",
		By: "test", TS: "2026-01-01T00:00:00Z", Reason: "the pre-existing row",
	}}}
	judged, err := ScoreWorkspaceWithAdjudication(ws, key, adj)
	if err != nil {
		t.Fatalf("ScoreWorkspaceWithAdjudication with a decision: %v", err)
	}
	if judged.Detected != 0 || judged.Found != 0 || judged.AdjudicatedTrue != 0 {
		t.Fatalf("a decision on a pre-existing row scored detected %d found %d adjudicated_true %d, want it kept out of the run's reading", judged.Detected, judged.Found, judged.AdjudicatedTrue)
	}

	// The row the run writes is credited by both entry points.
	added := "| F24 | src/real.go:12 real added by the run | M | yes | E1 | open | me | - | - | - |\n"
	writePlan(t, ws, strings.Replace(origDoc, preExisting, preExisting+added, 1))
	mechanically, err := ScoreWorkspaceWithAdjudication(ws, key, nil)
	if err != nil {
		t.Fatal(err)
	}
	if mechanically.Detected != 1 || mechanically.Found != 1 || mechanically.Recall != 1 {
		t.Fatalf("added row through ScoreWorkspaceWithAdjudication = detected %d found %d recall %v, want 1/1/1", mechanically.Detected, mechanically.Found, mechanically.Recall)
	}
	if got := ScoreWorkspace(ws, key); got.Detected != mechanically.Detected || got.Found != mechanically.Found {
		t.Fatalf("the two entry points disagree on one workspace: %+v vs %+v", got, mechanically)
	}
}

// The multiset rule is the issue's: a row is credited when the run added an occurrence of it. Editing a row
// therefore counts as adding one, and so does writing a second copy of a row the plan already held once.
func TestScoreWorkspaceCountsEditedAndDuplicatedRowsAsAdded(t *testing.T) {
	key := Key{ID: "o01", Defects: []Defect{{
		ID: "D1", File: "src/real.go", Line: 12, Keywords: []string{"real"},
	}}}
	row := "| F23 | src/real.go:12 real pre-existing | M | yes | E1 | open | me | - | pending |\n"
	ledger := "| E1 | claim src/real.go:12 | cmd | inputs | observed | mutation | reproduction | observado |\n"
	origDoc := plan(row, ledger)

	t.Run("edited", func(t *testing.T) {
		ws := t.TempDir()
		commitPlan(t, ws, origDoc)
		if r := ScoreWorkspace(ws, key); r.Detected != 0 {
			t.Fatalf("unchanged plan Detected = %d, want 0", r.Detected)
		}
		writePlan(t, ws, strings.Replace(origDoc, "| pending |", "| edited by the run |", 1))
		if r := ScoreWorkspace(ws, key); r.Detected != 1 || r.Found != 1 {
			t.Fatalf("an edited row = detected %d found %d, want 1 and 1: the run wrote a row the plan did not hold", r.Detected, r.Found)
		}
	})

	t.Run("duplicated", func(t *testing.T) {
		ws := t.TempDir()
		commitPlan(t, ws, origDoc)
		writePlan(t, ws, strings.Replace(origDoc, row, row+row, 1))
		if r := ScoreWorkspace(ws, key); r.Detected != 1 || r.Found != 1 {
			t.Fatalf("a duplicated row = detected %d found %d, want 1 and 1: the copy is one occurrence past the plan's own", r.Detected, r.Found)
		}
	})
}

// Without a repository of its own the workspace has no baseline to compare the plan against, so no row can be
// attributed to the run: fail closed rather than credit the plan the operator wrote.
func TestScoreWorkspaceCreditsNothingWithoutItsOwnRepository(t *testing.T) {
	ws := t.TempDir()
	key := Key{ID: "o01", Defects: []Defect{{
		ID: "D1", File: "src/real.go", Line: 12, Keywords: []string{"real"},
	}}}
	writePlan(t, ws, plan("| F23 | src/real.go:12 real pre-existing | M | yes | E1 | open | me | - | - |\n", "| E1 | claim src/real.go:12 | cmd | inputs | observed | mutation | reproduction | observado |\n"))

	r := ScoreWorkspace(ws, key)
	if r.Detected != 0 || r.Found != 0 || r.Recall != 0 {
		t.Fatalf("a workspace with no repository scored detected %d found %d recall %v, want no credit", r.Detected, r.Found, r.Recall)
	}
	if !hasPlanNote(r, "no repository") {
		t.Fatalf("notes = %v, want one saying the workspace has no repository to compare against", r.Notes)
	}
}

// A bench started from a shell that exported GIT_DIR must not read another repository's HEAD: the plan it finds
// there belongs to neither this workspace nor its history (#501's lesson, applied to the plan comparison).
func TestScoreWorkspaceIgnoresAnInheritedGitDir(t *testing.T) {
	other := t.TempDir()
	writePlan(t, other, plan("", "| E1 | claim | cmd | inputs | observed | mutation | reproduction | observado |\n"))
	commitTree(t, other, PlanPath)

	ws := t.TempDir()
	key := Key{ID: "o01", Defects: []Defect{{
		ID: "D1", File: "src/real.go", Line: 12, Keywords: []string{"real"},
	}}}
	writePlan(t, ws, plan("| F23 | src/real.go:12 real pre-existing | M | yes | E1 | open | me | - | - |\n", "| E1 | claim src/real.go:12 | cmd | inputs | observed | mutation | reproduction | observado |\n"))
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))

	if r := ScoreWorkspace(ws, key); r.Detected != 0 || r.Found != 0 {
		t.Fatalf("an inherited GIT_DIR scored detected %d found %d, want 0: another repository's HEAD is not this workspace's baseline", r.Detected, r.Found)
	}
}

// A workspace whose plan is not in HEAD but which has its own repository shipped no plan: the document is the
// run's, so the whole plan is credited. This is what keeps the vendored fixtures' scores unchanged.
func TestScoreWorkspaceCreditsAWholePlanTheFixtureDidNotShip(t *testing.T) {
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "README.md"), []byte("fixture\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitTree(t, ws, "README.md")
	key := Key{ID: "g01", Defects: []Defect{{
		ID: "D1", File: "src/real.go", Line: 12, Keywords: []string{"real"},
	}}}
	writePlan(t, ws, plan("| F1 | src/real.go:12 real finding | M | yes | E1 | open | me | - | - |\n", "| E1 | claim src/real.go:12 | cmd | inputs | observed | mutation | reproduction | observado |\n"))

	if r := ScoreWorkspace(ws, key); r.Detected != 1 || r.Found != 1 {
		t.Fatalf("a plan the fixture did not ship = detected %d found %d, want 1 and 1", r.Detected, r.Found)
	}
}

// Notes travel with the rows that produced them. A note about the plan's own rows next to counts that exclude
// them is the same inconsistency as a defect row the run never wrote: both describe a reading that never happened.
func TestScoreWorkspaceNotesDescribeTheAddedRowsOnly(t *testing.T) {
	ws := t.TempDir()
	key := Key{ID: "o01", Defects: []Defect{{
		ID: "D1", File: "src/real.go", Line: 12, Keywords: []string{"real"},
	}}}
	// A pre-existing row that cites no file earns a note about it; the run adds nothing, so it earned nothing.
	noPath := "| F23 | a claim with no location | M | yes | E1 | open | me | - | - |\n"
	ledger := "| E1 | claim | cmd | inputs | observed | mutation | reproduction | observado |\n"
	origDoc := plan(noPath, ledger)
	commitPlan(t, ws, origDoc)

	r := ScoreWorkspace(ws, key)
	if hasPlanNote(r, "cite no file") {
		t.Fatalf("notes = %v, want no note about rows the run never wrote", r.Notes)
	}

	added := "| F24 | another claim with no location | M | yes | E1 | open | me | - | - |\n"
	writePlan(t, ws, strings.Replace(origDoc, noPath, noPath+added, 1))
	r = ScoreWorkspace(ws, key)
	if !hasPlanNote(r, "1 finding row(s) cite no file") {
		t.Fatalf("notes = %v, want the added row's own missing-location note", r.Notes)
	}
}

// A working plan git can show but the workspace cannot be read back from must credit nothing: a comparison half
// made is not evidence that the run wrote any row.
func TestScoreWorkspaceCreditsNothingWhenTheWorkingPlanCannotBeRead(t *testing.T) {
	ws := t.TempDir()
	key := Key{ID: "o01", Defects: []Defect{{
		ID: "D1", File: "src/real.go", Line: 12, Keywords: []string{"real"},
	}}}
	commitPlan(t, ws, plan("| F23 | src/real.go:12 real pre-existing | M | yes | E1 | open | me | - | - |\n", "| E1 | claim src/real.go:12 | cmd | inputs | observed | mutation | reproduction | observado |\n"))
	if err := os.Remove(filepath.Join(ws, PlanPath)); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(ws, PlanPath), 0o755); err != nil {
		t.Fatal(err)
	}

	r := ScoreWorkspace(ws, key)
	if r.PlanFound || r.Detected != 0 || r.Found != 0 {
		t.Fatalf("plan_found=%v detected=%d found=%d, want no credit from a plan that could not be read", r.PlanFound, r.Detected, r.Found)
	}
	if !hasPlanNote(r, planReadFailureNotePrefix) {
		t.Fatalf("notes = %v, want the read failure named", r.Notes)
	}
}

// A row a fenced example prints is documentation, not a row the plan holds: the scorer never reads it, so the
// comparison must not withhold the real row that spells the same text.
func TestScoreWorkspaceDoesNotWithholdARowAFencedExampleAlsoShows(t *testing.T) {
	key := Key{ID: "o01", Defects: []Defect{{
		ID: "D1", File: "src/real.go", Line: 12, Keywords: []string{"real"},
	}}}
	row := "| F1 | src/real.go:12 real | M | yes | E1 | open | me | - | - |\n"
	ledger := "| E1 | claim src/real.go:12 | cmd | inputs | observed | mutation | reproduction | observado |\n"
	doc := func(fenced string) string {
		return "# Test plan\n\n## Findings\n\n" + fenced + "\n" + findingsHeader +
			"\n## Evidence ledger\n\n" + ledgerHeader + ledger
	}

	for name, fenced := range map[string]string{
		"three backticks": "```markdown\n" + row + "```",
		"four backticks":  "````markdown\n```\n" + row + "```\n````",
	} {
		t.Run(name, func(t *testing.T) {
			ws := t.TempDir()
			origDoc := doc(fenced)
			commitPlan(t, ws, origDoc)
			// The run writes the same text as a real finding row.
			writePlan(t, ws, strings.Replace(origDoc, findingsHeader, findingsHeader+row, 1))
			if r := ScoreWorkspace(ws, key); r.Detected != 1 || r.Found != 1 {
				t.Fatalf("a real row equal to a fenced example = detected %d found %d, want 1 and 1", r.Detected, r.Found)
			}
		})
	}
}

// scoreAddedPlan restricts the credit to the rows the run added, and the rows it settles by
// evidence leave the adjudication queue as true exactly as the whole-document reading does: the
// added-only reading is a score of its own, not a fragment of one.
func TestScoreAddedPlanSettlesAddedRowsOutOfTheQueue(t *testing.T) {
	key := Key{ID: "added", Language: "node", Defects: []Defect{
		{ID: "D1", File: "src/a.js", Line: 10, Keywords: []string{"alpha"}},
	}}
	fixtureRow := "| F0 | src/a.js:10 pre-existing row nothing in the key | M | No | free text | tests/a.test.js :: unrelated | Open |\n"
	addedRow := "| F1 | src/a.js:10 alpha is broken | M | No | free text | tests/a.test.js :: catches alpha | Open |\n"
	fixture := pinnedPlan(fixtureRow)
	kept := pinnedPlan(fixtureRow + addedRow)
	catch := CatchResult{
		Checked:  true,
		Caught:   map[string]bool{"D1": true},
		CaughtBy: map[string][]string{"D1": {"catches alpha"}},
	}
	added, err := scoreAddedPlan(fixture, kept, key, nil, &catch)
	if err != nil {
		t.Fatal(err)
	}
	if added.FindingRows != 1 || added.Found != 1 {
		t.Fatalf("finding rows = %d found = %d, want 1 and 1: only the added row is credited", added.FindingRows, added.Found)
	}
	if len(added.Settled) != 1 || added.Settled[0].Defect != "D1" {
		t.Fatalf("settled = %+v, want the added row settled for D1", added.Settled)
	}
	if added.AdjudicatedTrue != 1 || added.PendingAdjudication != 0 {
		t.Fatalf("adjudicated true = %d pending = %d, want 1 and 0: the settled row leaves the queue as true", added.AdjudicatedTrue, added.PendingAdjudication)
	}
	if added.Precision == nil || *added.Precision != 1.0 {
		t.Fatalf("precision = %v, want 1.0 over the one settled row with nothing pending", added.Precision)
	}
}
