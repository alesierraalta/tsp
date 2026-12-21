package plan

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

// Quote sanitises untrusted text the same way plan gap reports quote plan cells: single-line,
// bounded, stripped of ANSI/control characters, pipe- and backtick-safe, and guarded against
// instruction-shaped payloads.
func Quote(s string) string { return quote(s) }

// IsPlaceholder reports whether s is empty or matches the plan's placeholder vocabulary (-, n/a, none, tbd).
func IsPlaceholder(s string) bool { return placeholder.MatchString(strings.TrimSpace(s)) }

// SecurityCoverage is one Security coverage table row.
type SecurityCoverage struct {
	ID          string `json:"id"`
	Source      string `json:"source"`
	Kind        string `json:"kind"`
	Subject     string `json:"subject"`
	Disposition string `json:"disposition"`
	Reason      string `json:"reason"`
	EvidenceID  string `json:"evidence_id"`
}

// MarkdownRow renders the coverage row in the standard 7-column order for dry-run display.
func (c SecurityCoverage) MarkdownRow() string {
	reason := c.Reason
	if strings.TrimSpace(reason) == "" {
		reason = "-"
	}
	ev := c.EvidenceID
	if strings.TrimSpace(ev) == "" {
		ev = "-"
	}
	return fmt.Sprintf("| %s | %s | %s | %s | %s | %s | %s |",
		cellValue(c.ID), cellValue(c.Source), cellValue(c.Kind),
		cellValue(c.Subject), cellValue(c.Disposition), cellValue(reason), cellValue(ev))
}

// AppendSecurityCoverageResult names the IDs and 1-based line numbers written by AppendSecurityCoverage.
type AppendSecurityCoverageResult struct {
	EvidenceID    string
	EvidenceLine  int
	CoverageIDs   []string
	CoverageLines []int
}

// NextIDs reads the plan at path and returns the next free numeric suffix for Evidence ledger (E<n>)
// and Security coverage (C<n>) rows. It is read-only and intended for dry-run previews; writers always
// allocate IDs under LockPlanWithin.
func NextIDs(path string) (nextEvidence, nextCoverage int, err error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, 0, err
	}
	lines := strings.Split(string(raw), "\n")
	ev := scanSection(lines, "Evidence ledger")
	nextEvidence = nextNumber(ev, "E")
	heading, end, _ := securityCoverageRegion(lines)
	if heading >= 0 {
		cov := scanTable(lines, heading+1, end)
		nextCoverage = nextNumber(cov, "C")
	} else {
		nextCoverage = 1
	}
	return nextEvidence, nextCoverage, nil
}

func nextNumber(table tableScan, prefix string) int {
	highest := 0
	for _, r := range table.rows {
		id := strings.TrimSpace(cell(r.cells, 0))
		if len(id) <= len(prefix) || !strings.EqualFold(id[:len(prefix)], prefix) {
			continue
		}
		if n, err := strconv.Atoi(id[len(prefix):]); err == nil && n > highest {
			highest = n
		}
	}
	return highest + 1
}

// AppendSecurityCoverage appends an optional observed Evidence ledger row and one or more Security
// coverage rows in a single locked, atomic transaction. Before any byte moves on disk, the candidate
// document is validated through CheckDocument; any refusal leaves the plan file byte-for-byte unchanged.
func AppendSecurityCoverage(path string, evidence *Evidence, rows []SecurityCoverage) (AppendSecurityCoverageResult, error) {
	if len(rows) == 0 {
		return AppendSecurityCoverageResult{}, usagef("no security coverage rows to append")
	}
	if evidence != nil {
		if err := evidence.checkValues(); err != nil {
			return AppendSecurityCoverageResult{}, err
		}
	}
	for i, r := range rows {
		if err := r.checkValues(); err != nil {
			return AppendSecurityCoverageResult{}, fmt.Errorf("coverage row %d: %w", i+1, err)
		}
	}

	target := canonicalPath(path)
	lock, err := LockPlanWithin(target, lockWait)
	if err != nil {
		return AppendSecurityCoverageResult{}, err
	}
	defer UnlockPlan(lock)
	return appendSecurityCoverage(target, evidence, rows)
}

func (c SecurityCoverage) checkValues() error {
	for _, v := range []struct{ name, val string }{
		{"id", c.ID}, {"source", c.Source}, {"kind", c.Kind},
		{"subject", c.Subject}, {"disposition", c.Disposition},
		{"reason", c.Reason}, {"evidence id", c.EvidenceID},
	} {
		if strings.ContainsAny(v.val, "\n\r") {
			return usagef("%s carries a newline: a Security coverage row is one line", v.name)
		}
	}
	if strings.TrimSpace(c.ID) != "" && placeholder.MatchString(strings.TrimSpace(c.ID)) {
		return usagef("id %s is a placeholder", quote(c.ID))
	}
	if !pathCiteRe.MatchString(c.Source) {
		return usagef("source %s is not path:line", quote(c.Source))
	}
	if !coverageKinds[strings.ToLower(strings.TrimSpace(c.Kind))] {
		return usagef("kind %s must be surface, boundary, subsystem, or attack class", quote(c.Kind))
	}
	if placeholder.MatchString(strings.TrimSpace(c.Subject)) {
		return usagef("subject %s must not be empty or a placeholder", quote(c.Subject))
	}
	disp := strings.ToLower(strings.TrimSpace(c.Disposition))
	if !coverageDispositions[disp] {
		return usagef("disposition %s must be covered, blocked, excluded, or deferred", quote(c.Disposition))
	}
	if disp != "covered" && placeholder.MatchString(strings.TrimSpace(c.Reason)) {
		return usagef("%s row requires a reason", disp)
	}
	return nil
}

func appendSecurityCoverage(path string, evidence *Evidence, rows []SecurityCoverage) (AppendSecurityCoverageResult, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return AppendSecurityCoverageResult{}, err
	}
	lines := strings.Split(string(raw), "\n")
	var res AppendSecurityCoverageResult

	if evidence != nil {
		evCopy := *evidence
		heading, end := sectionRegion(lines, "Evidence ledger")
		if heading < 0 {
			return AppendSecurityCoverageResult{}, fmt.Errorf("the plan has no ## Evidence ledger section, so there is nowhere to record the row")
		}
		evTable := scanTable(lines, heading+1, end)
		if evTable.header == nil {
			return AppendSecurityCoverageResult{}, fmt.Errorf("the Evidence ledger section has no table, so the row has no columns to land in")
		}
		if _, message := interruptedTable("Evidence ledger", evTable); message != "" {
			return AppendSecurityCoverageResult{}, fmt.Errorf("%s; writing into a cut table is how rows get lost", message)
		}
		if strings.TrimSpace(evCopy.ID) == "" {
			evCopy.ID = nextID(evTable, "E")
		}
		for _, r := range evTable.rows {
			if strings.EqualFold(strings.TrimSpace(cell(r.cells, 0)), strings.TrimSpace(evCopy.ID)) {
				return AppendSecurityCoverageResult{}, fmt.Errorf("evidence %s is already row %d: this command never overwrites an observation", quote(evCopy.ID), r.line)
			}
		}
		evRow, err := evCopy.row(evTable.header)
		if err != nil {
			return AppendSecurityCoverageResult{}, err
		}
		evAfter := findingsEnd(evTable)
		lines = insertLine(lines, evAfter, evRow)
		res.EvidenceID = evCopy.ID
		res.EvidenceLine = evAfter + 1
	}

	present, covTable, columns, structural := coverageSectionProblems(lines)
	if !present {
		// Plans created before ## Security coverage existed (or --micro plans) can still receive
		// imported coverage by inserting the standard section before ## Evidence ledger (or at EOF).
		insertAt := len(lines)
		if evHeading, _ := sectionRegion(lines, "Evidence ledger"); evHeading >= 0 {
			insertAt = evHeading
		}
		sectionLines := []string{
			"## Security coverage",
			"",
			"| Id | Source | Kind | Subject | Disposition | Reason | Evidence id |",
			"|---|---|---|---|---|---|---|",
			"",
		}
		updated := make([]string, 0, len(lines)+len(sectionLines))
		updated = append(updated, lines[:insertAt]...)
		updated = append(updated, sectionLines...)
		updated = append(updated, lines[insertAt:]...)
		lines = updated
		if res.EvidenceLine > 0 && insertAt < res.EvidenceLine {
			res.EvidenceLine += len(sectionLines)
		}
		present, covTable, columns, structural = coverageSectionProblems(lines)
	}
	if !present || len(structural) > 0 || covTable.header == nil || columns == nil {
		return AppendSecurityCoverageResult{}, fmt.Errorf("cannot write Security coverage: %s", strings.Join(structural, "; "))
	}

	seen := map[string]int{}
	for _, r := range covTable.rows {
		seen[strings.ToLower(strings.TrimSpace(cell(r.cells, 0)))] = r.line
	}
	nextCov := nextNumber(covTable, "C")

	rendered := make([]string, 0, len(rows))
	res.CoverageIDs = make([]string, 0, len(rows))
	for _, item := range rows {
		if strings.TrimSpace(item.ID) == "" {
			item.ID = "C" + strconv.Itoa(nextCov)
			nextCov++
		}
		key := strings.ToLower(strings.TrimSpace(item.ID))
		if first, exists := seen[key]; exists {
			return AppendSecurityCoverageResult{}, fmt.Errorf("security coverage %s is already row %d: this command never overwrites a coverage row", quote(item.ID), first)
		}
		seen[key] = -1
		if strings.TrimSpace(item.EvidenceID) == "" && res.EvidenceID != "" {
			item.EvidenceID = res.EvidenceID
		}
		line, err := item.renderRow(covTable.header, columns)
		if err != nil {
			return AppendSecurityCoverageResult{}, err
		}
		rendered = append(rendered, line)
		res.CoverageIDs = append(res.CoverageIDs, item.ID)
	}

	covAfter := findingsEnd(covTable)
	updated := make([]string, 0, len(lines)+len(rendered))
	updated = append(updated, lines[:covAfter]...)
	updated = append(updated, rendered...)
	updated = append(updated, lines[covAfter:]...)
	lines = updated

	if res.EvidenceLine > 0 && covAfter < res.EvidenceLine {
		res.EvidenceLine += len(rendered)
	}
	res.CoverageLines = make([]int, len(rendered))
	for i := range rendered {
		res.CoverageLines[i] = covAfter + 1 + i
	}

	candidate := strings.Join(lines, "\n")
	if problems := CheckDocument(candidate); len(problems) > 0 {
		return AppendSecurityCoverageResult{}, fmt.Errorf("the rows would not pass plan check: %s; the plan is unchanged", strings.Join(problems, "; "))
	}
	if err := writePlan(path, candidate); err != nil {
		return AppendSecurityCoverageResult{}, err
	}
	return res, nil
}

func (c SecurityCoverage) renderRow(header []string, columns map[string]int) (string, error) {
	cells := make([]string, len(header))
	reason := c.Reason
	if strings.TrimSpace(reason) == "" {
		reason = "-"
	}
	ev := c.EvidenceID
	if strings.TrimSpace(ev) == "" {
		ev = "-"
	}
	cells[columns["id"]] = cellValue(c.ID)
	cells[columns["source"]] = cellValue(c.Source)
	cells[columns["kind"]] = cellValue(c.Kind)
	cells[columns["subject"]] = cellValue(c.Subject)
	cells[columns["disposition"]] = cellValue(c.Disposition)
	cells[columns["reason"]] = cellValue(reason)
	cells[columns["evidence id"]] = cellValue(ev)
	line := "| " + strings.Join(cells, " | ") + " |"
	if got := len(split(line)); got != len(header) {
		return "", usagef("a value in the row shifts its columns: the row reads as %d cells where the header has %d", got, len(header))
	}
	return line, nil
}
