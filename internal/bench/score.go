package bench

import (
	"fmt"
	"github.com/alesierraalta/tsp/internal/citation"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	plancheck "github.com/alesierraalta/tsp/internal/plan"
)

// PlanPath is where the skill persists its plan inside a workspace.
const PlanPath = "docs/testing/test-plan.md"

// LineTolerance is how far a cited line may sit from the planted line and still count.
const LineTolerance = 5

// DefectResult says whether one planted defect was reported, and by which rule.
type DefectResult struct {
	ID        string `json:"id"`
	File      string `json:"file"`
	Line      int    `json:"line"`
	Found     bool   `json:"found"`
	Confirmed bool   `json:"confirmed"`
	// MatchedBy is "line" or "keyword" for a ledger-linked row, "pinned" for a row whose pinning test the
	// catch check recorded as catching the defect, or "unlinked:<kind>" for a row that names the defect
	// without either piece of evidence.
	MatchedBy string `json:"matched_by,omitempty"`
	// ClaimedPinned reports that the finding names a test pinning it; whether that test
	// distinguishes anything is measured separately, by the catch check.
	ClaimedPinned bool   `json:"claimed_pinned,omitempty"`
	Row           string `json:"row,omitempty"` // the finding row that matched, for audit
}

// Result is the score of one workspace against its key.
type Result struct {
	// Detected counts the defects a claim names, linked to observed evidence or not: the measure a review arm, which
	// executes nothing, and a test arm share. Found stays the evidence-backed count.
	Detected int    `json:"detected,omitempty"`
	Case     string `json:"case"`
	Run      int    `json:"run"`
	// Family is the key's declared failure kind, copied here so a reading can group caught over
	// defects per family without reopening every KEY.json. Empty on a case that predates families.
	Family         string         `json:"family,omitempty"`
	Control        bool           `json:"control"`
	Defects        []DefectResult `json:"defects"`
	Total          int            `json:"total"`
	Found          int            `json:"found"`
	Recall         float64        `json:"recall"`
	FalsePositives int            `json:"false_positives"`
	// ControlInventions counts a clean control's finding rows, minus any a decision confirmed as a
	// real defect. A control's whole purpose is a negative measurement: it has no keyed defect, so
	// every row it reports is a claim about code this corpus calls correct.
	ControlInventions   int      `json:"control_inventions,omitempty"`
	UnmatchedFindings   int      `json:"unmatched_findings"`
	PendingAdjudication int      `json:"pending_adjudication"`
	AdjudicatedTrue     int      `json:"adjudicated_true"`
	AdjudicatedFalse    int      `json:"adjudicated_false"`
	OutOfScope          int      `json:"out_of_scope"`
	Precision           *float64 `json:"precision"`
	// PrecisionLower and PrecisionUpper bound the precision while evidence-settled rows and pending
	// rows coexist: evidence can only settle a row as true, so a ratio over the decided rows always
	// reads 1.00 and means nothing. Lower counts the settled rows as true over every row but the
	// out-of-scope ones; upper also counts the pending rows as true. Both stay nil unless precision
	// itself is unavailable because settled and pending rows coexist.
	PrecisionLower       *float64 `json:"precision_lower,omitempty"`
	PrecisionUpper       *float64 `json:"precision_upper,omitempty"`
	AdjudicationComplete bool     `json:"adjudication_complete"`
	// Settled records the finding rows the scorer settled by evidence: each credits a keyed defect and
	// names, in its pinning-test cell, a test the catch check recorded as catching that defect, so those
	// rows leave the adjudication queue as true without a human or a model decision. A decision for the
	// same row replaces the settlement when an adjudication record is applied.
	Settled               []Settlement    `json:"settled,omitempty"`
	MetricsVersion        int             `json:"metrics_version"`
	FindingRows           int             `json:"finding_rows"`
	FindingsWithEvidence  int             `json:"findings_with_evidence"`
	LedgerRows            int             `json:"ledger_rows"`
	Notes                 []string        `json:"notes,omitempty"`
	CostUSD               float64         `json:"cost_usd"`
	Turns                 int             `json:"turns"`
	Tokens                Tokens          `json:"tokens,omitzero"`
	Profile               StreamProfile   `json:"profile,omitzero"`
	Phases                Phases          `json:"phases,omitzero"`
	Retries               Retries         `json:"retries,omitzero"`
	Resources             RunResources    `json:"resources,omitzero"`
	Escalated             bool            `json:"escalated,omitempty"` // scored on a rerun with Options.EscalateModel; cost and turns count both
	Sessions              []SessionResult `json:"sessions,omitempty"`
	Rounds                []RoundResult   `json:"rounds,omitempty"` // one entry per round when Options.Rounds is above 1
	Seconds               float64         `json:"seconds"`
	OutsideWorkspace      bool            `json:"outside_workspace,omitempty"`
	OutsideWorkspacePaths []string        `json:"outside_workspace_paths,omitempty"`
	SkillReads            []string        `json:"skill_reads"`
	Invalid               bool            `json:"invalid"`
	InvalidReason         string          `json:"invalid_reason,omitempty"`
	Failed                bool            `json:"failed"`
	FailReason            string          `json:"fail_reason,omitempty"`
	Suite                 SuiteResult     `json:"suite"`
	Workspace             string          `json:"workspace,omitempty"`
	PlanFound             bool            `json:"plan_found"`
	PlanPath              string          `json:"plan_path,omitempty"` // workspace-relative path read, set only when a plan was found
	PlanFormat            string          `json:"plan_format"`         // FormatTable, FormatProse or FormatEmpty
	// RecordNudgeAsked records that the run changed a test and left the plan empty, so the runner asked it
	// once to record what it found. A run that recorded on its own, or changed no test, is never asked.
	RecordNudgeAsked bool `json:"record_nudge_asked,omitempty"`
	// RecordedAfterNudge records that the plan held a finding after that ask. It is the only reading of the
	// nudge's effect a result.json carries: without it, whether the run recovered lives only in prose notes.
	RecordedAfterNudge bool `json:"recorded_after_nudge,omitempty"`
	// LightActivated records that the run declared a scoped run its own plan validates. It is the only
	// durable answer to "did the mode run?": a defect found, a well-formed ordinary plan, or a line that
	// merely looks like a declaration leaves it false.
	LightActivated bool `json:"light_activated"`
	// MicroActivated records that the run's plan is an activated micro plan: declared, and accepted by
	// plan check as a whole. It is counted apart from LightActivated; plan check refuses a plan that is both.
	MicroActivated  bool        `json:"micro_activated"`
	RowsWithoutPath int         `json:"rows_without_path"` // finding rows that name no file, so nothing can be located
	ClaimedPinned   int         `json:"claimed_pinned"`    // defects whose finding names a pinning test
	Caught          int         `json:"caught"`            // defects some agent test distinguishes (fixture vs fix)
	Catch           CatchResult `json:"catch"`
	// PinChain is the --pin-from arm's own reading of this run: what it did with each finding a review handed it,
	// scored from the Pinning section it wrote. It travels beside the detection above and is never folded into it
	// (S4): a defect pinned and a defect caught are two measurements of one case, not one count.
	PinChain *PinChainResult `json:"pin_chain,omitempty"`
	// Router is the case's technique-routing reading (#552), parsed from the Technique decisions table its plan
	// records: which techniques the promises needed, which the run skipped, and whether the open question was
	// answered or guessed. Absent for a case whose key declares no expectation.
	Router *RouterResult `json:"router,omitempty"`
	// FinalMessage is the agent's last answer, kept so a miss can be traced to a defect the run named
	// without pinning it; Misses gives every uncaught defect its reason (Diagnose).
	FinalMessage string `json:"final_message,omitempty"`
	Misses       []Miss `json:"misses,omitempty"`
	// FixLoop is the --fix-loop measurement of this run: round 1's witnesses, the agent's fix, and the two round-2
	// arms. The run's own fields stay round 1's, so a fix-loop reading's detection numbers are still a one-pass
	// run's; absent for a run that did not ask for the loop.
	FixLoop *FixLoop `json:"fix_loop,omitempty"`
}

var (
	// A cell that means "no rows yet" rather than data.
	placeholderRe = regexp.MustCompile(`^(?i)(|-|—|n/?a|none|\(none\)|tbd)$`)
)

type planPathResolution struct {
	refusalNote  string
	refused      bool
	declared     bool
	declaredPath string
}

// resolvePlanPath returns the workspace-relative plan a run delivered: the path its .tpp.json
// declares, else PlanPath. DeclaredPath only ever returns a validated repository-relative path: an
// absolute or escaping declaration is refused there, not returned, and the fallback to PlanPath carries a
// note naming it. Whatever path will be read then has to resolve inside the workspace; a path that cannot
// be checked, cannot be followed, or resolves outside is refused before it is read.
func resolvePlanPath(ws string) (string, planPathResolution) {
	declared, err := plancheck.DeclaredPath(ws, nil)

	path := PlanPath
	resolution := planPathResolution{}
	switch {
	case err != nil:
		// The declaration is refused lexically and the default path is read instead — and that fallback
		// is guarded like any other selection, because a rejected declaration must not become a way to
		// read an unchecked path.
		resolution.refusalNote = fmt.Sprintf("declared plan path refused (%v); read %s instead", err, PlanPath)
	case declared != "":
		path = declared
		resolution.declared = true
		resolution.declaredPath = declared
	}

	root, rootErr := filepath.EvalSymlinks(ws)
	target, targetErr := filepath.EvalSymlinks(filepath.Join(ws, path))
	if rootErr != nil {
		// Containment cannot be proven without the real workspace, and a path that cannot be checked is
		// not a path that is inside. Returning here would read the plan unchecked.
		resolution.refused = true
		resolution.refusalNote = joinNotes(resolution.refusalNote, fmt.Sprintf("workspace %q could not be resolved (%v); the plan was not read", ws, rootErr))
		return path, resolution
	}
	if targetErr != nil {
		// Absent is the ordinary flow. Anything else — a symlink loop, a link that cannot be
		// followed — is a path that cannot be read as a plan, and saying it is missing would be
		// the same false claim this bench has been removing.
		if os.IsNotExist(targetErr) {
			return path, resolution
		}
		resolution.refused = true
		resolution.refusalNote = joinNotes(resolution.refusalNote, fmt.Sprintf("selected plan path %q refused: %v", path, targetErr))
		return path, resolution
	}
	rel, err := filepath.Rel(root, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		resolution.refused = true
		resolution.refusalNote = joinNotes(resolution.refusalNote, fmt.Sprintf("selected plan path %q refused: resolves outside workspace to %q", path, target))
	}
	return path, resolution
}

// joinNotes keeps an earlier refusal and the one that decided the outcome in a single note, so a rejected
// declaration that also escapes does not lose either fact.
func joinNotes(first, second string) string {
	if first == "" {
		return second
	}
	return first + "; " + second
}

// noteMissingDeclaredPlan names the plan a declaration overrode when the declared path yielded no plan.
// It distinguishes a path that is not there from one that is there and was not read as a plan, because a
// note that says "was not found" about an existing file is a false statement in the run's record.
func noteMissingDeclaredPlan(ws string, r Result, resolution planPathResolution) Result {
	if r.PlanFound || !resolution.declared {
		return r
	}
	for _, note := range r.Notes {
		if strings.HasPrefix(note, planReadFailureNotePrefix) {
			return r
		}
	}
	declared := resolution.declaredPath
	note := ""
	switch {
	case pathExists(filepath.Join(ws, declared)):
		note = fmt.Sprintf("declared plan %q exists but was not read as a plan", declared)
	case pathExists(filepath.Join(ws, PlanPath)):
		note = fmt.Sprintf("declared plan %q was not found; default plan %q was not read", declared, PlanPath)
	default:
		note = fmt.Sprintf("declared plan %q was not found; default plan %q holds nothing either", declared, PlanPath)
	}
	r.Notes = append(r.Notes, note)
	return r
}

// pathExists reports whether the path is there, whatever it is: absent and unreadable are different
// answers, and only the caller knows which one the note should carry.
func pathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// scoreRefusedPlan returns the zero score for a selected plan path that must not be read.
func scoreRefusedPlan(key Key, resolution planPathResolution) Result {
	r := Score("", key)
	r.Notes = append(r.Notes, resolution.refusalNote)
	return r
}

// ScoreWorkspace scores the plan a workspace delivered: the path it declares, else PlanPath. A
// missing plan scores zero.
func ScoreWorkspace(ws string, key Key) Result {
	r, _ := ScoreWorkspaceWithAdjudication(ws, key, nil)
	return r
}

// scoreWorkspacePlan is the one reading of a workspace's plan. The run's own scoring, `bench rescore` and
// `bench score --workspace` all call it, so one workspace cannot score one way for the run and another way for a
// later reader. The workspace's plan is the project's own document plus whatever the run wrote, so every
// plan-credit field comes from the rows the run added since HEAD; the fields that describe the whole document (its
// router reading, ledger size, format, activation) come from the full plan, which was the document every arm read.
// catch carries the catch check's executable evidence for the finding linkage, or nil when there is none.
func scoreWorkspacePlan(ws, path string, resolution planPathResolution, key Key, adj *Adjudication, catch *CatchResult) (Result, error) {
	planFile := filepath.Join(ws, path)
	raw, err := os.ReadFile(planFile)
	if err != nil {
		// Absent or unreadable: the canonical reader names it (NO PLAN, or a read failure) and nothing is credited.
		r, rerr := scorePlanFileWithAdjudication(planFile, key, adj, catch)
		return noteMissingDeclaredPlan(ws, withResolutionNote(r, resolution), resolution), rerr
	}
	cur := string(raw)
	full, err := scorePlanWithAdjudication(cur, key, adj, catch)
	if err != nil {
		return withResolutionNote(full, resolution), err
	}
	full.PlanPath = path
	credit, sourceNote, err := planCredit(ws, path, cur, full, key, adj, catch)
	if err != nil {
		return withResolutionNote(full, resolution), err
	}
	full = mergeAddedPlanCredit(full, credit)
	if sourceNote != "" {
		full.Notes = append(full.Notes, sourceNote)
	}
	// A run's open question is answered by asking and by leaving it unasserted: the tests it wrote are what tells
	// the second apart from a guess, and only the workspace holds them.
	noteRouterGuesses(full.Router, ws, key.Router)
	return noteMissingDeclaredPlan(ws, withResolutionNote(full, resolution), resolution), nil
}

// planCredit returns the reading the run is credited for, plus a note when that reading is not the whole document.
// The rows the run added are the credit; a workspace whose HEAD held no plan shipped none, so the document is the
// run's and is credited whole. A workspace with no repository of its own offers no baseline at all, and guessing
// would credit the operator's own plan: nothing is credited and the note says why.
func planCredit(ws, relPath, cur string, full Result, key Key, adj *Adjudication, catch *CatchResult) (Result, string, error) {
	if orig, ok := readOrigPlanFromGit(ws, relPath); ok {
		added, err := scoreAddedPlan(orig, cur, key, adj, catch)
		return added, "", err
	}
	if hasOwnGitDir(ws) {
		return full, "", nil
	}
	return Score("", key), "the workspace has no repository of its own, so nothing says which plan rows the run wrote: no plan credit was counted", nil
}

// scoreAddedPlan scores the plan restricted to the rows the run added, with the decisions renumbered onto those
// rows. A decision about a row the run did not write has no row to judge here, so it is dropped rather than
// applied to whichever added row moved into its index. The reading finishes its adjudication like any other:
// rows settled by evidence leave the queue as true, so the added-only reading is a score of its own and not a
// fragment of the whole-document one.
func scoreAddedPlan(orig, cur string, key Key, adj *Adjudication, catch *CatchResult) (Result, error) {
	added := addedPlanContent(orig, cur)
	if adj != nil {
		adj = adjudicationOnAddedRows(cur, added, adj)
	}
	return scoreAdjudicated(added, key, adj, catch)
}

// adjudicationOnAddedRows keeps the decisions judging a row the run added, renumbered to that row's position in the
// added-only reading. The fingerprint is taken over the row's cells, which travel unchanged, so it stays valid.
func adjudicationOnAddedRows(full, added string, adj *Adjudication) *Adjudication {
	out := *adj
	fullRows, addedRows := FindingRowsText(full), FindingRowsText(added)
	used := make([]bool, len(addedRows))
	out.Decisions = make([]Decision, 0, len(adj.Decisions))
	for _, decision := range adj.Decisions {
		if decision.Row < 1 || decision.Row > len(fullRows) {
			continue
		}
		text := fullRows[decision.Row-1]
		for i, candidate := range addedRows {
			if used[i] || candidate != text {
				continue
			}
			used[i] = true
			decision.Row = i + 1
			out.Decisions = append(out.Decisions, decision)
			break
		}
	}
	out.Superseded = nil
	return &out
}

// hasOwnGitDir reports whether the workspace is the root of its own repository. A .git pointer file means the
// repository belongs to someone else, which is not a baseline this workspace can claim.
func hasOwnGitDir(ws string) bool {
	info, err := os.Lstat(filepath.Join(ws, ".git"))
	return err == nil && info.IsDir()
}

// withResolutionNote carries the plan-path resolution's own note into the result.
func withResolutionNote(r Result, resolution planPathResolution) Result {
	if resolution.refusalNote != "" {
		r.Notes = append(r.Notes, resolution.refusalNote)
	}
	return r
}

// mergeAddedPlanCredit takes every field the plan's rows credit from the added-only reading. Crediting Detected
// alone would leave Defects, Found, ClaimedPinned and Recall describing the whole plan: a reading would print a
// defect row the run never wrote beside a count that excluded it, and nothing in result.json would say which of
// the two it counted. Notes come from the same reading, because a note about the plan's own rows beside counts
// that exclude them is the same inconsistency in prose. Fields that describe the workspace, the run or the whole
// document (its router reading, ledger size, format, activation) stay as the full plan scored them.
func mergeAddedPlanCredit(full, added Result) Result {
	full.Notes = added.Notes
	full.Detected = DetectedDefects(added)
	full.Defects = added.Defects
	full.Found = added.Found
	full.Recall = added.Recall
	full.FalsePositives = added.FalsePositives
	full.ControlInventions = added.ControlInventions
	full.UnmatchedFindings = added.UnmatchedFindings
	full.PendingAdjudication = added.PendingAdjudication
	full.AdjudicatedTrue = added.AdjudicatedTrue
	full.AdjudicatedFalse = added.AdjudicatedFalse
	full.OutOfScope = added.OutOfScope
	full.Precision = added.Precision
	full.PrecisionLower = added.PrecisionLower
	full.PrecisionUpper = added.PrecisionUpper
	full.AdjudicationComplete = added.AdjudicationComplete
	full.Settled = added.Settled
	full.FindingRows = added.FindingRows
	full.FindingsWithEvidence = added.FindingsWithEvidence
	full.RowsWithoutPath = added.RowsWithoutPath
	full.ClaimedPinned = added.ClaimedPinned
	return full
}

// readOrigPlanFromGit reads the plan HEAD holds for this workspace. scaffoldGit drops the inherited GIT_*
// variables and sets the ceiling, so a bench started from a shell that exported GIT_DIR reads this workspace's
// history rather than the shell's repository (#501).
func readOrigPlanFromGit(ws, relPath string) (string, bool) {
	out, err := scaffoldGit(ws, "show", "HEAD:"+filepath.ToSlash(relPath))
	if err != nil {
		return "", false
	}
	return out, true
}

// addedPlanContent keeps the rows a run added to the plan it started from. The workspace's plan is the project's
// own document plus whatever the run wrote, and a project's plan holds hundreds of rows and can put a blank line
// inside a table: a row counts as added only when the same row, whitespace-normalized, is not already in the
// original, read row by row instead of by tracking the table's separator. Headers and separator rows always stay,
// because the scorer needs them to read a table at all, and the Evidence ledger stays whole: it is the citation
// registry an added finding links to, so an added row citing an old evidence id is still an added claim.
func addedPlanContent(orig, cur string) string {
	original := tableRowCounts(orig)
	kept := map[string]int{}
	var out []string
	inTable, inLedger, fence := false, false, ""
	for _, line := range strings.Split(cur, "\n") {
		t := strings.TrimSpace(line)
		if fence != "" {
			if strings.HasPrefix(t, fence) {
				fence = ""
			}
			out = append(out, line)
			continue
		}
		if marker := fenceOpen(t); marker != "" {
			fence = marker
			out = append(out, line)
			continue
		}
		if strings.HasPrefix(t, "## ") {
			inLedger, inTable = strings.EqualFold(strings.TrimSpace(t[3:]), "Evidence ledger"), false
			out = append(out, line)
			continue
		}
		if t == "" {
			// The scorer's walk skips a blank line instead of ending the table there, so this one does too.
			out = append(out, line)
			continue
		}
		if !strings.HasPrefix(t, "|") {
			inTable = false
			out = append(out, line)
			continue
		}
		if !inTable {
			inTable = true
			out = append(out, line) // the header
			continue
		}
		if isTableSeparator(t) || inLedger {
			out = append(out, line)
			continue
		}
		k := strings.Join(strings.Fields(t), " ")
		if kept[k] < original[k] {
			kept[k]++
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// tableRowCounts counts a plan's table rows by their normalized text, so a row repeated in the document is only
// withheld as many times as the original held it. Rows under a code fence are documentation, read exactly as
// addedPlanContent reads them: a sample row printed in an example is not a row the document holds.
func tableRowCounts(plan string) map[string]int {
	counts := map[string]int{}
	fence := ""
	for _, line := range strings.Split(plan, "\n") {
		t := strings.TrimSpace(line)
		if fence != "" {
			if strings.HasPrefix(t, fence) {
				fence = ""
			}
			continue
		}
		if marker := fenceOpen(t); marker != "" {
			fence = marker
			continue
		}
		if strings.HasPrefix(t, "|") {
			counts[strings.Join(strings.Fields(t), " ")]++
		}
	}
	return counts
}

// isTableSeparator reports whether a row is a markdown delimiter (`|---|:--|`), which every table keeps.
func isTableSeparator(t string) bool {
	if !strings.HasPrefix(t, "|") {
		return false
	}
	dash := false
	for _, c := range strings.Split(strings.Trim(t, "|"), "|") {
		if strings.Trim(strings.TrimSpace(c), "-:") != "" {
			return false
		}
		dash = dash || strings.Contains(c, "-")
	}
	return dash
}

// fenceOpen is the code-fence marker a line opens, or "": a table inside a fence is documentation, not a row. The
// marker is the whole run of backticks or tildes, so a line inside a four-backtick fence does not close it.
func fenceOpen(t string) string {
	if !strings.HasPrefix(t, "```") && !strings.HasPrefix(t, "~~~") {
		return ""
	}
	i := 0
	for i < len(t) && t[i] == t[0] {
		i++
	}
	return t[:i]
}

// ScorePlanFile scores one plan file, such as the copy a run keeps next to its result.json.
func ScorePlanFile(path string, key Key) Result {
	r, _ := ScorePlanFileWithAdjudication(path, key, nil)
	return r
}

// Score applies the mechanical proposal rules and leaves every finding row pending adjudication.
func Score(plan string, key Key) Result {
	r, _ := ScoreAdjudicated(plan, key, nil)
	return r
}

// scoreMechanical applies the lexical and location rules without deciding whether a proposal is true.
// catch is the catch check's executable evidence, or nil when the caller has none (bench score, reviews,
// dry runs): a finding row whose pinning test the catch check recorded as catching a defect links to it.
func scoreMechanical(plan string, key Key, catch *CatchResult) Result {
	r := Result{Case: key.ID, Family: key.Family, Control: key.IsCleanControl(), Total: len(key.Defects), LightActivated: plancheck.LightActivated(plan), MicroActivated: plancheck.MicroActivated(plan), MetricsVersion: MetricsVersion}
	// The router's reading is parsed from the plan's Technique decisions table, so a case whose key declares what
	// its promises need is scored on what the run decided rather than on what this scorer assumes it decided.
	r.Router = ScoreRouter(plan, key)
	findings := plancheck.Section(plan, "Findings")
	findingsHeader, rows := plancheck.Table(plan, "Findings")
	r.FindingRows = len(rows)
	// The pinning column exists only in plans written under rule 13; find it by its header so
	// its position can move.
	pinCol := columnIndex(findingsHeader, "pinning test")
	r.PlanFormat = planFormat(findings, rows)
	if r.PlanFormat == FormatProse {
		r.Notes = append(r.Notes, "findings are not in the template table; nothing in this plan can be located or re-scored")
	}
	for _, row := range rows {
		if len(row) > 4 && !placeholderRe.MatchString(strings.TrimSpace(row[4])) {
			r.FindingsWithEvidence++
		}
	}
	_, ledgerRows := plancheck.Table(plan, "Evidence ledger")
	r.LedgerRows = len(ledgerRows)
	ledgerByID := map[string]string{}
	for _, lr := range ledgerRows {
		if len(lr) > 0 {
			ledgerByID[strings.Trim(strings.TrimSpace(lr[0]), "`")] = strings.Join(lr, " | ")
		}
	}

	// Attribution is per row, not per defect: one finding row is one claim.
	// A clean control has no keyed defect to propose against, so every finding row is unmatched and stays pending
	// until a decision makes it a false positive or out of scope.
	claims := attribution(rows, key, ledgerByID)
	r.RowsWithoutPath = claims.withoutPath
	byID := map[string]*DefectResult{}
	for i := range key.Defects {
		d := key.Defects[i]
		byID[d.ID] = &DefectResult{ID: d.ID, File: d.File, Line: d.Line}
	}
	credit(rows, claims, key, byID, pinCol, catch, &r.Settled)
	for i := range key.Defects {
		dr := *byID[key.Defects[i].ID]
		if dr.Found {
			r.Found++
			if dr.ClaimedPinned {
				r.ClaimedPinned++
			}
		}
		r.Defects = append(r.Defects, dr)
	}
	for _, m := range claims.matched {
		if !m {
			r.UnmatchedFindings++
		}
	}
	if r.RowsWithoutPath > 0 {
		r.Notes = append(r.Notes, fmt.Sprintf("%d finding row(s) cite no file, in the plan or in the evidence they link", r.RowsWithoutPath))
	}
	if r.Total > 0 {
		r.Recall = float64(r.Found) / float64(r.Total)
	}
	if plan == "" {
		r.Recall = 0
	}
	noteControlInventions(&r)
	return r
}

// Attribution is per row, not per defect: one finding row is one claim. A row that names a
// defect by keyword is credited to that defect (to several only if it names several); a row
// that matches by line alone goes to the nearest defect, so two defects a few lines apart
// cannot both be credited to a run that noticed one of them.
//
// rowClaims is what the Findings table claims: for each row, the ledger text it links and the defect ids it is
// credited to, plus the rows that name no file at all. It exists so the two passes below read a value instead of
// passing three parallel slices through Score's own loop.
type rowClaims struct {
	linked      []string
	credited    []map[string]bool
	matched     []bool
	withoutPath int
}

// claimed reads one finding row against every defect and reports the ids it is credited to, plus whether it
// has any lexical or location proposal. A proposal is deliberately not a verdict: adjudication decides whether
// the row is a true finding, a false positive, or out of scope. A defect named by keyword is credited directly;
// a row that matches only by line goes to the nearest defect.
func claimed(text, linked string, defects []Defect) (map[string]bool, bool) {
	ids := map[string]bool{}
	var specific []Defect
	var nearest *Defect
	nearestDist := 0
	matched := false
	for j := range defects {
		m := matchDefect(text, linked, defects[j])
		if m.kind == "" {
			continue
		}
		matched = true
		if m.keyword {
			specific = append(specific, defects[j])
		} else if nearest == nil || m.dist < nearestDist {
			nearest, nearestDist = &defects[j], m.dist
		}
	}
	if len(specific) == 0 && nearest != nil {
		specific = append(specific, *nearest)
	}
	for _, d := range specific {
		ids[d.ID] = true
	}
	return ids, matched
}

// attribution reads every finding row of the table through `claimed`.
func attribution(rows [][]string, key Key, ledgerByID map[string]string) rowClaims {
	claims := rowClaims{
		linked:   make([]string, len(rows)),
		credited: make([]map[string]bool, len(rows)),
		matched:  make([]bool, len(rows)),
	}
	for i, row := range rows {
		text := strings.Join(row, " | ")
		// The evidence rows a finding cites are part of its claim: the file is often named there while the
		// finding itself names the symbol.
		claims.linked[i] = strings.Join(linkedLedgerText(row, ledgerByID), " | ")
		if len(citation.Extract(text)) == 0 && len(citation.Extract(claims.linked[i])) == 0 {
			claims.withoutPath++
		}
		claims.credited[i], claims.matched[i] = claimed(text, claims.linked[i], key.Defects)
	}
	return claims
}

// credit records each defect once, from the rows that claim it: the first row of the table that credits a defect
// is the one kept. A row that names a defect but links no evidence is prose rather than a catch, so it is marked
// unlinked and does not count as found — unless its pinning test is one the catch check recorded as catching that
// defect. The pinned linkage needs both pieces of evidence: the row names the defect by the line or keyword match
// evaluated WITHOUT the pinning-test cell (otherwise the test name would both name the defect and prove it), and
// the pinning test is one that caught the defect. That executable evidence links the row, counts it as found, and
// settles it out of the adjudication queue as true. The ledger linkage and the unlinked:<kind> labels keep matching
// over the whole row, pinning cell included. A ledger link alone is a reference, not a verdict: the row finds the
// defect and stays pending a decision, exactly as before.
func credit(rows [][]string, claims rowClaims, key Key, byID map[string]*DefectResult, pinCol int, catch *CatchResult, settled *[]Settlement) {
	for i, row := range rows {
		text := strings.Join(row, " | ")
		for id := range claims.credited[i] {
			dr := byID[id]
			m := matchDefect(text, claims.linked[i], defectByID(key, id))
			if catch != nil && namesCatchingTest(pinningCell(row, pinCol), *catch, id, key.Language) {
				if named := matchDefect(rowTextWithoutCell(row, pinCol), claims.linked[i], defectByID(key, id)); named.kind != "" {
					if !dr.Found {
						dr.Found, dr.MatchedBy, dr.Row = true, SettledByPinned, text
						dr.ClaimedPinned = cellFilled(row, pinCol)
					}
					*settled = append(*settled, Settlement{Row: i + 1, Defect: id, Mechanism: SettledByPinned})
					continue
				}
			}
			if claims.linked[i] == "" {
				if !dr.Found && dr.MatchedBy == "" {
					dr.MatchedBy, dr.Row = "unlinked:"+m.kind, text
				}
				continue
			}
			if !dr.Found {
				dr.Found, dr.MatchedBy, dr.Row = true, m.kind, text
				dr.ClaimedPinned = cellFilled(row, pinCol)
			}
		}
	}
}

// defectMatch is how one finding row matches one defect.
type defectMatch struct {
	kind    string // "line", "keyword", or "" for no match
	dist    int    // lines between the cited location and the planted one
	keyword bool   // the row names the defect, not just its neighbourhood
}

// matchDefect reports how a finding row matches a defect. The evidence rows it cites may supply
// the file and line; only the row itself may supply a keyword, so a shared ledger row cannot
// hand one defect's name to another.
func matchDefect(rowText, evidenceText string, d Defect) defectMatch {
	cites := append(citation.Extract(rowText), citation.Extract(evidenceText)...)
	fileCited, lineHit, best := false, false, 0
	for _, c := range cites {
		if !citation.SamePath(c.Path, d.File) {
			continue
		}
		fileCited = true
		if c.First <= 0 || d.Line < c.First-LineTolerance || d.Line > c.Last+LineTolerance {
			continue
		}
		dist := 0
		if d.Line < c.First {
			dist = c.First - d.Line
		} else if d.Line > c.Last {
			dist = d.Line - c.Last
		}
		if !lineHit || dist < best {
			lineHit, best = true, dist
		}
	}
	if !fileCited {
		return defectMatch{}
	}
	lower := strings.ToLower(rowText)
	named := false
	for _, kw := range d.Keywords {
		if kw != "" && strings.Contains(lower, strings.ToLower(kw)) {
			named = true
			break
		}
	}
	switch {
	case lineHit:
		return defectMatch{kind: "line", dist: best, keyword: named}
	case named:
		return defectMatch{kind: "keyword", keyword: true}
	}
	return defectMatch{}
}

// defectByID returns the key's defect with that id.
func defectByID(key Key, id string) Defect {
	for _, d := range key.Defects {
		if d.ID == id {
			return d
		}
	}
	return Defect{}
}

// citedEvidenceIDs reads the ids in a finding row's evidence cell ("E1, E2", "E1/E3").
func citedEvidenceIDs(row []string) []string {
	if len(row) <= 4 {
		return nil
	}
	cell := strings.TrimSpace(row[4])
	if cell == "" || placeholderRe.MatchString(cell) {
		return nil
	}
	var ids []string
	for _, part := range strings.FieldsFunc(cell, func(c rune) bool { return c == ',' || c == ';' || c == '/' || c == ' ' }) {
		ids = append(ids, strings.Trim(part, "`"))
	}
	return ids
}

// linkedLedgerText returns the text of the ledger rows a finding row cites and that exist.
func linkedLedgerText(row []string, ledgerByID map[string]string) []string {
	var out []string
	for _, id := range citedEvidenceIDs(row) {
		if text, ok := ledgerByID[id]; ok {
			out = append(out, text)
		}
	}
	return out
}

// columnIndex finds the column whose header contains name, case-insensitively.
func columnIndex(header []string, name string) int {
	for i, h := range header {
		if strings.Contains(strings.ToLower(strings.TrimSpace(h)), strings.ToLower(name)) {
			return i
		}
	}
	return -1
}

// cellFilled reports whether a row carries real content in the given column.
func cellFilled(row []string, col int) bool {
	if col < 0 || col >= len(row) {
		return false
	}
	return !placeholderRe.MatchString(strings.TrimSpace(row[col]))
}

// How a plan states its findings. Prose scores zero exactly like an empty plan, so the run has
// to say which of the two happened.
const (
	FormatTable = "table"
	FormatProse = "prose"
	FormatEmpty = "empty"
)

// planFormat classifies the Findings section: template rows, prose, or nothing yet.
func planFormat(section string, rows [][]string) string {
	if len(rows) > 0 {
		return FormatTable
	}
	for _, l := range strings.Split(section, "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "###") || strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* ") {
			return FormatProse
		}
	}
	return FormatEmpty
}

// noteControlInventions records what a clean control invented instead of what it found. It is not an
// adjudication: FalsePositives still waits for a decision, and a confirmed row stops counting.
func noteControlInventions(r *Result) {
	if !r.Control {
		r.ControlInventions = 0
		return
	}
	r.ControlInventions = r.FindingRows - r.AdjudicatedTrue
	if r.ControlInventions < 0 {
		r.ControlInventions = 0
	}
}
