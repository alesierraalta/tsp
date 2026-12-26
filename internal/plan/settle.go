package plan

import (
	"fmt"
	"os"
	"strings"
)

// SettleEdit is the change `plan settle` makes to one existing Findings row: the status the row now holds, and the
// witness or reason that status owes. A field the caller leaves empty keeps the row's own cell, so settling a
// repaired defect does not erase the evidence it was recorded with.
type SettleEdit struct {
	ID        string
	Status    string
	Test      string
	Reason    string
	VerdictBy string
}

// Settle rewrites one Findings row in place after its verdict changed — the repair that landed, the witness that
// now passes, the defect that will not be fixed — and returns the 1-based line it rewrote.
//
// It exists because add-finding is append-only on purpose: a second row for one defect would split its history,
// and a hand-edited row is a verdict nobody checked. Only a writer that names the row it settles, validates the
// document it produces and holds the plan's own lock may move a verdict.
//
// Every refusal leaves the file byte-identical: the candidate may add no breach of CheckDocument — the rules
// `plan check` runs — before a single byte moves. Whether a settled witness really behaves as its status claims is
// `plan check --pins`'s question, not this writer's: a weak test cannot be detected by rewriting a table.
func Settle(path string, edit SettleEdit) (int, error) {
	target := canonicalPath(path)
	lock, err := LockPlanWithin(target, lockWait)
	if err != nil {
		return 0, err
	}
	defer UnlockPlan(lock)
	return settle(target, edit)
}

// settle is the transaction Settle holds the plan's lock across: one read, one candidate row, one write.
func settle(path string, edit SettleEdit) (int, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	candidate, line, err := settledDocument(string(raw), edit)
	if err != nil {
		return 0, err
	}
	if err := writePlan(path, candidate); err != nil {
		return 0, err
	}
	return line, nil
}

// settledDocument is the document Settle would write and the line it rewrites, or why it refuses. Follow asks it
// too, so no command it suggests is one Settle turns down. Breaches the plan already had are not the edit's.
func settledDocument(doc string, edit SettleEdit) (string, int, error) {
	lines := strings.Split(doc, "\n")
	table, err := findingsTable(lines)
	if err != nil {
		return "", 0, err
	}
	finding, line, err := settledRow(table, edit)
	if err != nil {
		return "", 0, err
	}
	if err := finding.checkValues(false); err != nil {
		return "", 0, err
	}
	old := lines[line-1]
	if got := len(split(old)); got != len(table.header) {
		return "", 0, fmt.Errorf("line %d holds %d cells where the header has %d, so rewriting it would lose text; the plan is unchanged", line, got, len(table.header))
	}
	row, err := finding.renderOver(split(old), table.header, finding.Status, false)
	if err != nil {
		return "", 0, err
	}
	if strings.HasSuffix(old, "\r") {
		row += "\r"
	}
	candidate := strings.Join(replaceLine(lines, line, row), "\n")
	if added := addedBreaches(doc, candidate); len(added) > 0 {
		return "", 0, fmt.Errorf("the settled row would not pass plan check: %s; the plan is unchanged", strings.Join(added, "; "))
	}
	return candidate, line, nil
}

// addedBreaches is what plan check reports on after and did not already report on before.
func addedBreaches(before, after string) []string {
	had := map[string]int{}
	for _, p := range CheckDocument(before) {
		had[p]++
	}
	var added []string
	for _, p := range CheckDocument(after) {
		if had[p]--; had[p] < 0 {
			added = append(added, p)
		}
	}
	return added
}

// settledRow reads the one row the edit names, applies the edit and checks the obligations the target status
// carries. The witness and the reason keep the row's own value unless the caller supplies one: a settled row
// already names the test that holds its verdict, and the decision that keeps a defect is the decision being made
// now, which is why a reason is never inherited.
func settledRow(table tableScan, edit SettleEdit) (Finding, int, error) {
	if strings.TrimSpace(edit.ID) == "" {
		return Finding{}, 0, usagef("--id is required: the Findings row this settle rewrites")
	}
	status, err := settleStatus(edit.Status)
	if err != nil {
		return Finding{}, 0, err
	}
	if err := unfitValues(table.header, status, edit); err != nil {
		return Finding{}, 0, err
	}
	resolvedID := edit.ID
	match := resolveIDRef(edit.ID, rowIDs(table))
	if len(match.ambiguous) > 0 {
		return Finding{}, 0, ambiguousIDError("--id", edit.ID, match.ambiguous)
	}
	if match.found {
		resolvedID = match.resolved
	}
	matches := rowsWithID(table, resolvedID)
	switch len(matches) {
	case 0:
		return Finding{}, 0, fmt.Errorf("the plan holds no finding %s, so there is nothing to settle", quote(edit.ID))
	case 1:
	default:
		return Finding{}, 0, fmt.Errorf("the plan holds finding %s on lines %d and %d, so settle cannot tell which row to rewrite",
			quote(edit.ID), matches[0].line, matches[1].line)
	}
	finding := findingFromRow(matches[0], table.header)
	if strings.TrimSpace(edit.Test) != "" {
		finding.Test = edit.Test
	}
	if strings.TrimSpace(edit.Reason) != "" {
		finding.Reason = edit.Reason
	}
	if strings.TrimSpace(edit.VerdictBy) != "" {
		finding.VerdictBy = edit.VerdictBy
	}
	finding.Status = status
	if settledStatus.MatchString(status) && placeholder.MatchString(strings.TrimSpace(finding.Test)) {
		return Finding{}, 0, usagef("--status %s is settled, so the row owes the witness that holds it: pass --test '<suite path> :: <test name>'", status)
	}
	if status == "rejected" || status == "wontfix" {
		if strings.TrimSpace(edit.Reason) == "" {
			return Finding{}, 0, usagef("--status %s owes the reason the defect stays: pass --reason '<why>'", status)
		}
		if placeholder.MatchString(strings.TrimSpace(finding.Reason)) {
			return Finding{}, 0, usagef("--reason is a placeholder, so it says nothing about why the defect stays")
		}
	}
	return finding, matches[0].line, nil
}

// settleStatus reads --status against the closed vocabulary the checker enforces, so the writer and the checker
// cannot drift: a value outside it is refused with the list rather than written, and an empty one is not read as
// `open` — settling is a decision, and a decision nobody named is not one.
func settleStatus(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", usagef("--status is required: one of %s", FindingsStatusList)
	}
	status, breach := findingStatus(raw)
	if breach != "" {
		return "", usagef("--status %s is not one of: %s", quote(raw), FindingsStatusList)
	}
	return status, nil
}

// unfitValues refuses a value the caller supplied where the table has no column to carry it: accepting the flag
// and dropping the text would record a verdict whose witness or reason is nowhere in the plan.
func unfitValues(header []string, status string, edit SettleEdit) error {
	// A rejection still lands without a Reason column: the caller is told the reason is not in the plan.
	if status == "rejected" {
		edit.Reason = ""
	}
	for _, v := range []struct{ flag, column, value string }{
		{"--test", "pinning test", edit.Test},
		{"--reason", "reason", edit.Reason},
		{"--verdict-by", "verdict by", edit.VerdictBy},
	} {
		if strings.TrimSpace(v.value) != "" && columnIndex(header, v.column) < 0 {
			return usagef("%s cannot land: the Findings header has no %s column", v.flag, v.column)
		}
	}
	return nil
}

// rowsWithID returns every row whose Id cell names id. A cell may wrap the id in backticks, and the other readers
// -- `plan check --pins` and `--replay` -- strip them before matching, so this reads an id the same way. The
// checker refuses a repeated id, so a table that holds two is already broken; settle refuses to pick one and leave
// the other claiming the same defect.
func rowsWithID(table tableScan, id string) []row {
	var matches []row
	at := idColumn(table.header)
	want := NormalizeID(id)
	for _, r := range table.rows {
		if strings.EqualFold(NormalizeID(cell(r.cells, at)), want) {
			matches = append(matches, r)
		}
	}
	return matches
}

// findingFromRow reads one Findings row into the value the writer renders, by column name: a row that moved does
// not move the reading with it.
func findingFromRow(r row, header []string) Finding {
	cols := columnsOf(header)
	return Finding{
		ID:           cell(r.cells, idColumn(header)),
		Location:     cell(r.cells, cols.find),
		Severity:     cell(r.cells, columnIndex(header, "severity")),
		DataSafe:     cell(r.cells, columnIndex(header, "data safe")),
		Evidence:     cell(r.cells, cols.evidence),
		Test:         cell(r.cells, cols.pin),
		Status:       cell(r.cells, cols.status),
		VerdictBy:    cell(r.cells, columnIndex(header, "verdict by")),
		Reason:       cell(r.cells, columnIndex(header, "reason")),
		Fingerprint:  cell(r.cells, cols.fingerprint),
		Causality:    cell(r.cells, cols.causality),
		Reproduction: cell(r.cells, columnIndex(header, "reproduction")),
	}
}

// replaceLine puts row where the 1-based line at sits, leaving every other line where it was.
func replaceLine(lines []string, at int, row string) []string {
	out := append([]string{}, lines...)
	if at >= 1 && at <= len(out) {
		out[at-1] = row
	}
	return out
}

// HasReasonColumn reports whether the plan's Findings table can carry a settle's reason.
func HasReasonColumn(path string) bool {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	table, err := findingsTable(strings.Split(string(raw), "\n"))
	return err == nil && columnIndex(table.header, "reason") >= 0
}
