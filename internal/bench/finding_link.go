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

// pinningCell returns the text of a finding row's pinning-test cell, or "" when the column is missing
// or holds a placeholder. The cell lists one or more "suite path :: test name" entries, separated by
// ", " or "; " and optionally backtick-quoted.
func pinningCell(row []string, pinCol int) string {
	if pinCol < 0 || pinCol >= len(row) {
		return ""
	}
	cell := strings.TrimSpace(strings.Trim(row[pinCol], "`"))
	if placeholderRe.MatchString(cell) {
		return ""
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

// namesCatchingTest reports whether the pinning cell names a test the catch check recorded as catching
// the defect. The cell can list several tests, so the match looks for each recorded test's name inside
// the cell at a word boundary instead of comparing the whole cell: a cell that lists several tests
// names each of them, and a note after a test name does not hide it. A name that is only a prefix of a
// longer name in the cell ("TestFoo" inside "TestFooBar") does not match.
func namesCatchingTest(cell string, catch CatchResult, defectID, language string) bool {
	if cell == "" {
		return false
	}
	for _, caught := range catch.CaughtBy[defectID] {
		if cellNamesTest(cell, caught, language) {
			return true
		}
	}
	return false
}

// cellNamesTest reports whether the pinning cell names the recorded test, in the runner's own naming:
// exact for node and the other runners, the test part after the package qualifier for go, and the
// "path::test[param]" form for python, which a plan writes as "path :: test".
func cellNamesTest(cell, caught, language string) bool {
	if strings.TrimSpace(cell) == caught {
		return true
	}
	switch language {
	case "go":
		// go test reports package.Test[/sub]; the cell names the test part. The package path itself
		// holds dots and slashes, so try each dot-delimited suffix, longest first, and take the one
		// the cell names at a word boundary.
		for i := 0; i < len(caught); i++ {
			if caught[i] == '.' && containedAtBoundary(cell, caught[i+1:]) {
				return true
			}
		}
		return false
	case "python":
		// pytest reports path::test[param]; a plan writes "path :: test", so compare on the
		// normalized form and, for a parametrized catch, on the path plus the bare test name. The
		// file is part of the recorded name, so a cell naming another file's test does not match.
		norm := normalizeCell(cell)
		if containedAtBoundary(norm, caught) {
			return true
		}
		base := caught
		if i := strings.LastIndex(caught, "::"); i >= 0 {
			if j := strings.Index(caught[i+2:], "["); j >= 0 {
				base = caught[:i+2+j]
			}
		}
		if base != caught && containedAtBoundary(norm, base) {
			return true
		}
		if !strings.Contains(cell, "::") {
			// A cell that names no path matches the bare test name.
			name := caught
			if i := strings.LastIndex(caught, "::"); i >= 0 {
				name = caught[i+2:]
			}
			if j := strings.Index(name, "["); j >= 0 {
				name = name[:j]
			}
			return containedAtBoundary(cell, name)
		}
		return false
	default:
		return containedAtBoundary(cell, caught)
	}
}

// normalizeCell removes the spaces a plan writes around the "::" that separates a suite path from a
// test name, so the cell can be compared with the runner's own "path::test" form.
func normalizeCell(cell string) string {
	cell = strings.ReplaceAll(cell, " :: ", "::")
	cell = strings.ReplaceAll(cell, " ::", "::")
	return strings.ReplaceAll(cell, ":: ", "::")
}

// containedAtBoundary reports whether name appears in cell at a word boundary. Before the name, only
// spaces, tabs, backticks and quotes may intervene, and the next real character must be the start of
// the cell or one of ":,;" — so a name inside a path ("retry" inside "tests/retry.test.js") or the
// tail of a longer free-text name ("foo" inside "b foo") does not match. After the name, only spaces,
// tabs, backticks and quotes may intervene, and the next real character must be the end of the cell or
// one of ",;()" — so a name that is only a prefix of a longer name ("TestFoo" inside "TestFooBar"), or
// the bare name of a parametrized pytest test ("test_foo" before "[param]"), does not match.
func containedAtBoundary(cell, name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i+len(name) <= len(cell); {
		j := strings.Index(cell[i:], name)
		if j < 0 {
			return false
		}
		start, end := i+j, i+j+len(name)
		before := start
		for before > 0 && strings.ContainsRune(" \t`\"'", rune(cell[before-1])) {
			before--
		}
		after := end
		for after < len(cell) && strings.ContainsRune(" \t`\"'", rune(cell[after])) {
			after++
		}
		okBefore := before == 0 || strings.ContainsRune(":,;", rune(cell[before-1]))
		okAfter := after == len(cell) || strings.ContainsRune(",;()", rune(cell[after]))
		if okBefore && okAfter {
			return true
		}
		i = start + 1
	}
	return false
}
