package bench

import (
	"strings"
)

// SettlementMechanism names how the scorer settled a finding row without a human or a model decision.
const (
	// SettledByPinned: the row names the defect by the line or keyword match evaluated WITHOUT the
	// pinning-test cell, and names, in that cell, a test the catch check recorded as catching the
	// defect. The cell is excluded from the naming match so a test name cannot both name the defect
	// and prove it; the ledger linkage and the "unlinked:<kind>" labels keep matching the whole row.
	SettledByPinned = "pinned"
)

// Settlement records one finding row the scorer settled by evidence: the row names a keyed defect
// without its pinning-test cell and names, in that cell, a test the catch check recorded as catching
// that defect, so the row leaves the adjudication queue as true. A ledger link alone does not settle
// a row: it is a reference to a command's record, and the row stays pending until a person or a model
// decides it.
type Settlement struct {
	Row       int    `json:"row"`       // 1-based Findings row
	Defect    string `json:"defect"`    // the keyed defect the row links to
	Mechanism string `json:"mechanism"` // SettledByPinned
}

// pinningTestName reads the test name a finding row's pinning cell names: the part after "::" (the
// template's "suite path :: test name" shape), else the whole cell. A placeholder cell names none.
func pinningTestName(row []string, pinCol int) string {
	if pinCol < 0 || pinCol >= len(row) {
		return ""
	}
	cell := strings.TrimSpace(strings.Trim(row[pinCol], "`"))
	if placeholderRe.MatchString(cell) {
		return ""
	}
	if i := strings.LastIndex(cell, "::"); i >= 0 {
		cell = strings.TrimSpace(strings.Trim(cell[i+2:], "`"))
	}
	return cell
}

// rowTextWithoutCell joins the row's cells except col. The pinned linkage names a defect with this
// text: the pinning-test cell is excluded so a test name cannot both name the defect and prove it.
func rowTextWithoutCell(row []string, col int) string {
	parts := make([]string, 0, len(row))
	for i, cell := range row {
		if i != col {
			parts = append(parts, cell)
		}
	}
	return strings.Join(parts, " | ")
}

// namesCatchingTest reports whether the test the row's pinning cell names is one the catch check
// recorded as catching the defect. The match uses the runner's own naming — the same conventions
// reportMatcher applies: exact for node, a "."-suffixed package qualifier for Go, and a "file::test"
// form (optionally parametrized) for Python.
func namesCatchingTest(name string, catch CatchResult, defectID, language string) bool {
	if name == "" {
		return false
	}
	for _, caught := range catch.CaughtBy[defectID] {
		switch {
		case caught == name:
			return true
		case language == "go" && strings.HasSuffix(caught, "."+name):
			return true
		case language == "python" && strings.Contains(caught, "::"):
			last := caught[strings.LastIndex(caught, "::")+2:]
			if last == name || strings.HasPrefix(last, name+"[") {
				return true
			}
		}
	}
	return false
}
