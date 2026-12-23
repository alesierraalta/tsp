package plan

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
)

var (
	bareIDRef     = regexp.MustCompile(`^([A-Za-z]+)([0-9]+)$`)
	suffixedIDRef = regexp.MustCompile(`^([A-Za-z]+)([0-9]+)-[0-9a-z]{4}$`)
)

// NormalizeID is the one form ids are compared in: trimmed, without the backticks a table cell may wrap
// around them.
func NormalizeID(raw string) string {
	return strings.TrimSpace(strings.Trim(strings.TrimSpace(raw), "`"))
}

// idRefMatch is one short-reference lookup against a table's id column: the full id when it resolves, or
// every suffixed candidate when the bare number is ambiguous.
type idRefMatch struct {
	resolved  string
	found     bool
	ambiguous []string
}

// resolveIDRef resolves want against the ids a table already holds. An exact id always wins; a bare
// `<prefix><number>` resolves only when exactly one suffixed row carries that number.
func resolveIDRef(want string, ids []string) idRefMatch {
	w := NormalizeID(want)
	if w == "" {
		return idRefMatch{}
	}
	for _, raw := range ids {
		id := NormalizeID(raw)
		if strings.EqualFold(id, w) {
			return idRefMatch{resolved: id, found: true}
		}
	}
	m := bareIDRef.FindStringSubmatch(w)
	if m == nil {
		return idRefMatch{}
	}
	wantNumber, err := strconv.Atoi(m[2])
	if err != nil {
		return idRefMatch{}
	}
	seen := map[string]bool{}
	var candidates []string
	for _, raw := range ids {
		id := NormalizeID(raw)
		sm := suffixedIDRef.FindStringSubmatch(id)
		if sm == nil || !strings.EqualFold(sm[1], m[1]) {
			continue
		}
		gotNumber, err := strconv.Atoi(sm[2])
		if err != nil || gotNumber != wantNumber {
			continue
		}
		key := strings.ToLower(id)
		if seen[key] {
			continue
		}
		seen[key] = true
		candidates = append(candidates, id)
	}
	switch len(candidates) {
	case 0:
		return idRefMatch{}
	case 1:
		return idRefMatch{resolved: candidates[0], found: true}
	default:
		return idRefMatch{ambiguous: candidates}
	}
}

func rowIDs(table tableScan) []string {
	ids := make([]string, 0, len(table.rows))
	for _, r := range table.rows {
		ids = append(ids, cell(r.cells, 0))
	}
	return ids
}

func quotedIDs(ids []string) string {
	quoted := make([]string, len(ids))
	for i, id := range ids {
		quoted[i] = quote(id)
	}
	return strings.Join(quoted, ", ")
}

// ambiguousIDError names every full id a short reference matches, so the operator can pass one of them.
func ambiguousIDError(kind, want string, candidates []string) error {
	return fmt.Errorf("%s %s matches %d rows (%s): pass the full id", kind, quote(want), len(candidates), quotedIDs(candidates))
}

// resolveEvidenceRefs resolves every evidence id in a cell and returns the cell with full ids written in it,
// preserving the separators the caller used. An empty cell part is left alone.
func resolveEvidenceRefs(raw string, ledger tableScan) (string, error) {
	ids := rowIDs(ledger)
	var b strings.Builder
	resolvePart := func(part string) error {
		if part == "" {
			return nil
		}
		core := NormalizeID(part)
		if core == "" {
			b.WriteString(part)
			return nil
		}
		match := resolveIDRef(core, ids)
		if len(match.ambiguous) > 0 {
			return fmt.Errorf("--evidence names %s, which matches %d rows in the Evidence ledger (%s): pass the full id", quote(core), len(match.ambiguous), quotedIDs(match.ambiguous))
		}
		if !match.found {
			return fmt.Errorf("--evidence names %s, which is not a row in the Evidence ledger: add the ledger row first, this command writes findings only", quote(core))
		}
		if part != core {
			b.WriteString("`" + match.resolved + "`")
		} else {
			b.WriteString(match.resolved)
		}
		return nil
	}
	start := 0
	for i := 0; i < len(raw); i++ {
		switch raw[i] {
		case ',', ';', '/', ' ':
			if err := resolvePart(raw[start:i]); err != nil {
				return "", err
			}
			b.WriteByte(raw[i])
			start = i + 1
		}
	}
	if err := resolvePart(raw[start:]); err != nil {
		return "", err
	}
	return b.String(), nil
}

// ResolveEvidenceIDRefs resolves each id against the Evidence ledger of the plan at path. Unknown ids are
// returned unchanged so the caller's own validation reports them; an ambiguous short reference is refused.
func ResolveEvidenceIDRefs(path string, ids []string) ([]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ids, nil
	}
	ledger := scanSection(strings.Split(string(raw), "\n"), "Evidence ledger")
	known := rowIDs(ledger)
	out := append([]string(nil), ids...)
	for i, id := range ids {
		if strings.TrimSpace(id) == "" {
			continue
		}
		match := resolveIDRef(id, known)
		if len(match.ambiguous) > 0 {
			return ids, ambiguousIDError("evidence id", id, match.ambiguous)
		}
		if match.found {
			out[i] = match.resolved
		}
	}
	return out, nil
}
