package plan

import (
	"fmt"
	"os"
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
	return highestIDNumber(table, prefix) + 1
}

// AppendSecurityCoverage appends an optional observed Evidence ledger row and one or more Security
// coverage rows in a single locked, atomic transaction. Before any byte moves on disk, the candidate
// document is validated through CheckDocument; any refusal leaves the plan file byte-for-byte unchanged.
func AppendSecurityCoverage(path string, evidence *Evidence, rows []SecurityCoverage) (AppendSecurityCoverageResult, error) {
	if err := validateCoverageAppend(evidence, rows); err != nil {
		return AppendSecurityCoverageResult{}, err
	}
	target := canonicalPath(path)
	lock, err := LockPlanWithin(target, lockWait)
	if err != nil {
		return AppendSecurityCoverageResult{}, err
	}
	defer UnlockPlan(lock)
	return appendSecurityCoverage(target, evidence, rows)
}

// garakImportMarker is the Reproduction text import-garak writes into every Evidence ledger row it
// creates. The marker is what makes a report citation attributable to this importer: a hand-written
// ledger row that happens to cite the same digest is not an import the plan already made.
const garakImportMarker = "tsp plan import-garak"

// checkGarakDigest refuses a digest that is not the exact shape the ledger cites, so a malformed key
// can never silently match nothing and let a duplicate import through.
func checkGarakDigest(digest string) error {
	if !digestRe.MatchString("sha256:" + digest) {
		return usagef("garak report sha256 %s is not a sha256 digest", quote(digest))
	}
	return nil
}

// GarakReportImported reports whether the plan at path already holds an Evidence ledger row written
// by import-garak (its Reproduction carries the importer's marker) that cites reportSHA256, and the
// id of the first such row when one does. It is read-only: the dry run calls it to refuse a report the
// plan already imported, and the writer calls it again under the plan lock so the refusal and the
// append share one lock.
func GarakReportImported(path, reportSHA256 string) (evidenceID string, imported bool, err error) {
	if err := checkGarakDigest(reportSHA256); err != nil {
		return "", false, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", false, err
	}
	id, imported := garakImportedReport(string(raw), reportSHA256)
	return id, imported, nil
}

// garakImportedReport reads the Evidence ledger the checker reads and returns the id of the first
// import-garak row that cites digest anywhere in the row: the importer cites the digest in Inputs and
// repeats it in Observed, and a row that carries it in any other cell claims the import just the same.
func garakImportedReport(doc, digest string) (string, bool) {
	header, rows := Table(doc, "Evidence ledger")
	if header == nil {
		return "", false
	}
	repro := columnIndex(header, "reproduction")
	for _, row := range rows {
		if !strings.Contains(cell(row, repro), garakImportMarker) {
			continue
		}
		for _, c := range row {
			if citesDigest(c, digest) {
				return cell(row, 0), true
			}
		}
	}
	return "", false
}

// citesDigest reports whether s cites exactly digest after a sha256: prefix. A longer hex run after
// the prefix is a different digest, not this one.
func citesDigest(s, digest string) bool {
	needle := "sha256:" + digest
	for start := 0; start < len(s); start++ {
		at := strings.Index(s[start:], needle)
		if at < 0 {
			return false
		}
		end := start + at + len(needle)
		if end >= len(s) || !isHexByte(s[end]) {
			return true
		}
		start += at
	}
	return false
}

func isHexByte(b byte) bool {
	switch {
	case b >= '0' && b <= '9', b >= 'a' && b <= 'f', b >= 'A' && b <= 'F':
		return true
	}
	return false
}

// GarakReimportError is the exact refusal a garak import owes a report the plan already imported: it
// names the report, the digest that was already cited, and the Evidence ledger row that cited it.
func GarakReimportError(reportPath, reportSHA256, evidenceID string) error {
	return fmt.Errorf("%s (sha256:%s) was already imported as %s; nothing written", reportPath, reportSHA256, evidenceID)
}

// AppendGarakCoverage is AppendSecurityCoverage for one garak report import. Under the same plan lock
// the write holds, it refuses a report the plan already imported — an Evidence ledger row written by
// import-garak already cites the report's sha256 — and any refusal, like every other check in the
// transaction, leaves the plan byte-for-byte unchanged. A different report (a different digest)
// imports normally with fresh ids.
func AppendGarakCoverage(path, reportPath, reportSHA256 string, evidence *Evidence, rows []SecurityCoverage) (AppendSecurityCoverageResult, error) {
	if err := checkGarakDigest(reportSHA256); err != nil {
		return AppendSecurityCoverageResult{}, err
	}
	if err := validateCoverageAppend(evidence, rows); err != nil {
		return AppendSecurityCoverageResult{}, err
	}
	target := canonicalPath(path)
	lock, err := LockPlanWithin(target, lockWait)
	if err != nil {
		return AppendSecurityCoverageResult{}, err
	}
	defer UnlockPlan(lock)
	id, imported, err := GarakReportImported(target, reportSHA256)
	if err != nil {
		return AppendSecurityCoverageResult{}, err
	}
	if imported {
		return AppendSecurityCoverageResult{}, GarakReimportError(reportPath, reportSHA256, id)
	}
	return appendSecurityCoverage(target, evidence, rows)
}

// validateCoverageAppend refuses, before the plan is read or locked, every invocation that carries no
// rows or values no coverage row may hold.
func validateCoverageAppend(evidence *Evidence, rows []SecurityCoverage) error {
	if len(rows) == 0 {
		return usagef("no security coverage rows to append")
	}
	if evidence != nil {
		if err := evidence.checkValues(); err != nil {
			return err
		}
	}
	for i, r := range rows {
		if err := r.checkValues(); err != nil {
			return fmt.Errorf("coverage row %d: %w", i+1, err)
		}
	}
	return nil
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
			id, err := nextID(evTable, "E")
			if err != nil {
				return AppendSecurityCoverageResult{}, err
			}
			evCopy.ID = id
		}
		for _, r := range evTable.rows {
			if strings.EqualFold(NormalizeID(cell(r.cells, 0)), NormalizeID(evCopy.ID)) {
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
		seen[strings.ToLower(NormalizeID(cell(r.cells, 0)))] = r.line
	}
	ledgerIDs := rowIDs(scanSection(lines, "Evidence ledger"))
	allocTable := covTable
	allocTable.rows = append([]row(nil), covTable.rows...)

	rendered := make([]string, 0, len(rows))
	res.CoverageIDs = make([]string, 0, len(rows))
	for _, item := range rows {
		if strings.TrimSpace(item.ID) == "" {
			allocated, err := nextID(allocTable, "C")
			if err != nil {
				return AppendSecurityCoverageResult{}, err
			}
			item.ID = allocated
		}
		key := strings.ToLower(NormalizeID(item.ID))
		if first, exists := seen[key]; exists {
			return AppendSecurityCoverageResult{}, fmt.Errorf("security coverage %s is already row %d: this command never overwrites a coverage row", quote(item.ID), first)
		}
		seen[key] = -1
		if strings.TrimSpace(item.EvidenceID) == "" && res.EvidenceID != "" {
			item.EvidenceID = res.EvidenceID
		} else if strings.TrimSpace(item.EvidenceID) != "" {
			match := resolveIDRef(item.EvidenceID, ledgerIDs)
			if len(match.ambiguous) > 0 {
				return AppendSecurityCoverageResult{}, fmt.Errorf("security coverage %s cites evidence %s, which matches %d ledger rows (%s): pass the full id", quote(item.ID), quote(item.EvidenceID), len(match.ambiguous), quotedIDs(match.ambiguous))
			}
			if match.found {
				item.EvidenceID = match.resolved
			}
		}
		line, err := item.renderRow(covTable.header, columns)
		if err != nil {
			return AppendSecurityCoverageResult{}, err
		}
		allocTable.rows = append(allocTable.rows, row{cells: []string{item.ID}})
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
