// Package plan writes and checks docs/testing/test-plan.md against the contract the
// test-strategy skill persists. Format compliance is deterministic work: a binary does it once
// instead of every session re-deriving the structure from prose.
package plan

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/alesierraalta/rdd-plus/internal/assets"
)

// TemplatePath is where the skeleton lives inside the embedded skills.
const TemplatePath = "test-strategy/assets/test-plan-template.md"

// DefaultPath is where the skill persists the plan.
const DefaultPath = "docs/testing/test-plan.md"

// Template returns the shipped plan skeleton.
func Template() (string, error) {
	data, err := fs.ReadFile(assets.Skills(), TemplatePath)
	if err != nil {
		return "", fmt.Errorf("read embedded template: %w", err)
	}
	return string(data), nil
}

// Init writes the skeleton to path. An existing plan is never overwritten unless force is set:
// the plan never shrinks, so replacing one is a decision, not a default.
func Init(path string, force bool) error {
	if _, err := os.Stat(path); err == nil && !force {
		return fmt.Errorf("%s already exists; pass --force to replace it", path)
	}
	body, err := Template()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(body), 0o644)
}

var (
	pathCiteRe  = regexp.MustCompile(`[A-Za-z0-9_./\\-]+\.[A-Za-z][A-Za-z0-9]*:\d+`)
	placeholder = regexp.MustCompile(`^(?i)(|-|—|n/?a|none|\(none\)|tbd)$`)
	// A finding whose verdict asserts the defect is real owes a test that holds it.
	settledStatus = regexp.MustCompile(`(?i)\b(confirmed|fixed)\b`)
	// A scoped run declares itself in one plan-header line, `Light: <blast radius> · touches
	// <classes>`. The declaration is the cheap half of the decision: a binary can read its shape and
	// whether the plan corroborates the target it names, never whether the change was really bounded.
	// The whitespace class stays inside the line: a declaration is one header line, and a match that can
	// start on the previous line would name the wrong line as its home.
	lightLineRe  = regexp.MustCompile(`^[ \t]*Light:[ \t]*(.*)$`)
	lightShapeRe = regexp.MustCompile(`^(.+?)[ \t]*·[ \t]*touches[ \t]*(.*)$`)
)

// findingsStatuses is the Findings status vocabulary the plan documents. It is the membership the
// checker enforces; FindingsStatusList spells the same list for every message that has to offer it.
var findingsStatuses = map[string]bool{
	"open": true, "confirmed": true, "fixed": true, "rejected": true, "wontfix": true,
}

// FindingsStatusList is the closed Findings vocabulary in one string, so the list a reader is shown is
// the list the checker enforces: a status the vocabulary does not carry (`resolved`) is answered rather
// than silently read as `open`.
const FindingsStatusList = "open, confirmed, fixed, rejected, wontfix"

// Check reads a plan and returns everything that breaks the contract, most structural first.
// Every breach that names a row or a cell carries its file line, so the reader opens the plan at the row
// instead of grepping for the text the message quotes.
// An empty result means the plan is well formed, not that the testing was good.
func Check(path string) ([]string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return CheckDocument(string(raw)), nil
}

// CheckDocument is Check on the document itself, so the rules can be read against a document that has
// never been written to disk. The rules live in one place because a second copy would drift.
func CheckDocument(doc string) []string {
	lines := strings.Split(doc, "\n")
	// Keep the digest/admission lineage's malformed-row rule alongside the line-aware checker: the two
	// scanners answer different questions, and an unescaped pipe must be reported even when the row's
	// shifted cells prevent a line-aware rule from finding a later breach.
	problems := tableProblems(doc)

	heading, end := sectionRegion(lines, "Findings")
	if heading < 0 {
		// Nothing to point at: a section that does not exist never gets an invented location.
		return append(problems, "no Findings section")
	}
	findings := scanTable(lines, heading+1, end)
	if findings.header == nil {
		prose := strings.Join(lines[heading+1:end], "\n")
		if strings.Contains(prose, "###") || strings.Contains(prose, "- ") {
			return append(problems, fmt.Sprintf("line %d: the Findings section is not a table: prose cannot be located, honoured, or re-scored", heading+1))
		}
		return append(problems, fmt.Sprintf("line %d: the Findings section has no table", heading+1))
	}
	// The ledger is the one other table the check reads back. A plan without one simply has no rows to
	// corroborate against, exactly as before: sectionRegion reports it missing and the scan returns empty.
	ledger := scanSection(lines, "Evidence ledger")
	ranked := scanSection(lines, "Ranked targets")
	layers := scanSection(lines, "Layer matrix")

	// A table a stray line cut in two is reported before the rows it kept: the rows under the cut were never
	// read, so everything the check says below is said about a part of the table.
	for _, t := range []struct {
		name string
		scan tableScan
	}{
		{"Findings", findings}, {"Evidence ledger", ledger}, {"Ranked targets", ranked}, {"Layer matrix", layers},
	} {
		if line, message := interruptedTable(t.name, t.scan); message != "" {
			problems = append(problems, fmt.Sprintf("line %d: %s", line, message))
		}
	}
	ledgerIDs := map[string]bool{}
	for _, r := range ledger.rows {
		id := cell(r.cells, 0)
		ledgerIDs[id] = true
		if label := cell(r.cells, len(r.cells)-1); strings.EqualFold(label, "razonado") {
			problems = append(problems, fmt.Sprintf("line %d: evidence %s is labelled razonado: a hypothesis belongs under Hypotheses, never in the ledger", r.line, quote(id)))
		}
	}

	iFind := columnIndex(findings.header, "finding")
	iEvidence := columnIndex(findings.header, "evidence")
	iPin := columnIndex(findings.header, "pinning test")
	iStatus := columnIndex(findings.header, "status")
	for _, r := range findings.rows {
		id := quote(cell(r.cells, 0))
		if iFind >= 0 && !pathCiteRe.MatchString(cell(r.cells, iFind)) {
			problems = append(problems, fmt.Sprintf("line %d: finding %s cites no path:line, so nothing can be located", r.line, id))
		}
		ev := cell(r.cells, iEvidence)
		switch {
		case iEvidence < 0 || placeholder.MatchString(ev):
			problems = append(problems, fmt.Sprintf("line %d: finding %s cites no evidence row", r.line, id))
		default:
			for _, part := range strings.FieldsFunc(ev, func(r rune) bool { return r == ',' || r == ';' || r == '/' || r == ' ' }) {
				if part = strings.Trim(part, "`"); part != "" && !ledgerIDs[part] {
					problems = append(problems, fmt.Sprintf("line %d: finding %s cites evidence %s, which is not a row in the Evidence ledger", r.line, id, quote(part)))
				}
			}
		}
		status, breach := findingStatus(cell(r.cells, iStatus))
		if breach != "" {
			problems = append(problems, fmt.Sprintf("line %d: finding %s %s", r.line, id, breach))
		}
		if settledStatus.MatchString(status) && (iPin < 0 || placeholder.MatchString(cell(r.cells, iPin))) {
			problems = append(problems, fmt.Sprintf("line %d: finding %s is settled but names no pinning test", r.line, id))
		}
	}
	if lightProblems, declared := lightReport(lines); declared {
		problems = append(problems, lightProblems...)
	}
	return problems
}

// findingStatus reads a Findings status cell against the closed vocabulary the plan documents. It is the
// breach the check used to hide: the old `confirmed|fixed` regex read `resolved` as unsettled, so the row
// silently stopped owing the test that holds its verdict and the plan still passed. The returned status
// is trimmed and lowercased for the settled rule; the breach, when there is one, is ready to follow the
// finding id.
func findingStatus(raw string) (string, string) {
	status := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case status == "":
		return "", "has no status: one of " + FindingsStatusList
	case !findingsStatuses[status]:
		return status, fmt.Sprintf("status \"%s\" is not one of: %s", quote(raw), FindingsStatusList)
	}
	return status, ""
}

// LedgerRow is one row of the Evidence ledger, with the cells a machine reads resolved by column name
// rather than by position. `Admit` is the single command the row declares and `Digest` the output that
// command was observed to produce; both are empty on a plan written before those columns existed.
//
// Cells and HeaderCells are the number of cells the row's line and its table's header hold as the
// table splitter reads them. The two differ exactly when an unescaped `|` cut a cell, which shifts
// every column to its right: a reader can then refuse the row instead of reading the wrong cell as the
// command. Both are zero for a row a caller assembled by hand rather than read from a document.
type LedgerRow struct {
	ID           string
	Claim        string
	Executed     string
	Admit        string
	Inputs       string
	Observed     string
	Digest       string
	Normalize    string
	Mutation     string
	Reproduction string
	Label        string
	Cells        int
	HeaderCells  int
}

// Ledger reads the Evidence ledger exactly where Check reads it and resolves every machine column by
// name. Order is the document's; ID stays the first cell and Label the last, the same reading Check
// does, so a row with extra or truncated cells is reported rather than silently dropped. Rows the table
// already skips, a separator or a placeholder row, stay skipped.
func Ledger(doc string) []LedgerRow {
	rows, header := table(section(doc, "Evidence ledger"))
	if header == nil {
		return nil
	}
	// Column names are matched by substring, so each name below is the whole word the header cell
	// carries and shares it with no other column: `admit` never resolves to `Executed`, `digest` never
	// resolves to `Observed` or to the mutation column, and `normalize` resolves to nothing else.
	index := map[string]int{}
	for _, name := range []string{"claim", "executed", "admit", "inputs", "observed", "digest", "normalize", "mutation", "reproduction"} {
		index[name] = columnIndex(header, name)
	}
	ledger := make([]LedgerRow, 0, len(rows))
	for _, row := range rows {
		r := LedgerRow{ID: cell(row, 0), Label: cell(row, len(row)-1), Cells: len(row), HeaderCells: len(header)}
		for _, f := range []struct {
			name  string
			field *string
		}{
			{"claim", &r.Claim},
			{"executed", &r.Executed},
			{"admit", &r.Admit},
			{"inputs", &r.Inputs},
			{"observed", &r.Observed},
			{"digest", &r.Digest},
			{"normalize", &r.Normalize},
			{"mutation", &r.Mutation},
			{"reproduction", &r.Reproduction},
		} {
			*f.field = cell(row, index[f.name])
		}
		ledger = append(ledger, r)
	}
	return ledger
}

// digestRe is the only shape a recorded digest may take: it is exactly what Digest returns, so a
// recorded cell is always comparable to a fresh observation and a typo can never be pinned.
var digestRe = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// RecordDigest returns doc with the named ledger row's Digest cell replaced by digest, every other
// byte of the document unchanged. It is the one writer in this package: Check, Ledger and Gaps only
// read, so this is where a wrong splice could corrupt a plan.
//
// The ledger is located exactly where Check and Ledger locate it, and the Digest column is resolved by
// the same substring match Ledger resolves it with, so the writer and the readers can never disagree
// about which column is which. The row is found by its first cell and the cell is spliced by byte
// offset: a row may carry a backslash-escaped pipe in any cell, so the cell is cut where split cuts it
// rather than by re-rendering the row, which would rewrite escapes and spacing nobody asked to touch.
// Recording the digest a cell already holds is a no-op, so a rerun rewrites nothing.
func RecordDigest(doc, id, digest string) (string, error) {
	if !digestRe.MatchString(digest) {
		return "", fmt.Errorf("digest %q is not a sha256 digest: a Digest cell carries sha256:<64 lowercase hex>, the form a fresh observation takes", digest)
	}
	start, end, ok := sectionBounds(doc, "Evidence ledger")
	if !ok {
		return "", fmt.Errorf("the document has no Evidence ledger section, so there is no row %s to record", id)
	}
	body := doc[start:end]
	_, header := table(body)
	if header == nil {
		return "", fmt.Errorf("the Evidence ledger section holds no table, so there is no row %s to record", id)
	}
	iDigest := columnIndex(header, "digest")
	if iDigest < 0 {
		return "", fmt.Errorf("the Evidence ledger header names no Digest column, so row %s has nowhere to record %s", id, digest)
	}

	// The section's own lines are walked the way table walks them, so the row a reader sees is the row
	// this writes, and the offset in doc is carried alongside so the splice never re-joins cells.
	seenHeader := false
	lineStart := start
	for _, line := range strings.Split(body, "\n") {
		t := strings.TrimSpace(line)
		if !strings.HasPrefix(t, "|") {
			// A blank line inside the section is not the end of its table, and table skips it too: stopping
			// here refused a row the reader can see.
			if t == "" {
				lineStart += len(line) + 1
				continue
			}
			if seenHeader {
				break
			}
			lineStart += len(line) + 1
			continue
		}
		cells := split(t)
		if !seenHeader {
			seenHeader = true
			lineStart += len(line) + 1
			continue
		}
		if isSeparator(cells) || len(cells) == 0 || placeholder.MatchString(cell(cells, 0)) {
			lineStart += len(line) + 1
			continue
		}
		if cell(cells, 0) != id {
			lineStart += len(line) + 1
			continue
		}
		cs, ce, ok := cellSpan(line, iDigest)
		if !ok {
			// cellSpan cuts the cells split cuts, so the Digest column has no cell exactly when the row
			// is shorter than it: one refusal, not two spellings of the same fact.
			return "", fmt.Errorf("evidence %s has %d cells, so the Digest column (%d) has no cell in that row; restore it before recording", id, len(cells), iDigest)
		}
		// Replace the cell's own bytes and nothing else: a cell that holds a value keeps the spacing its
		// author wrote around it, so a rerun with the same digest is byte-identical. A cell that holds no
		// value has no spacing around a value to keep, so the digest is framed by one space and the row
		// still reads as a table row instead of colliding with the next pipe.
		raw := line[cs:ce]
		content := strings.TrimSpace(raw)
		if content == "" {
			if raw == "" {
				return doc[:lineStart+cs] + digest + doc[lineStart+ce:], nil
			}
			return doc[:lineStart+cs] + " " + digest + " " + doc[lineStart+ce:], nil
		}
		first := lineStart + cs + strings.Index(raw, content)
		return doc[:first] + digest + doc[first+len(content):], nil
	}
	return "", fmt.Errorf("evidence %s is not a row in the Evidence ledger, so the plan has nothing to record against", id)
}

// cellSpan returns the byte span one cell occupies in a markdown table row, cut exactly where split
// cuts it, so RecordDigest can splice a single cell instead of re-rendering the row. A backslash-
// escaped pipe is part of its cell, never a delimiter.
func cellSpan(line string, i int) (start, end int, ok bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return 0, 0, false
	}
	base := strings.Index(line, trimmed)
	inner := trimmed
	if strings.HasSuffix(inner, "|") {
		inner = inner[:len(inner)-1]
	}
	if strings.HasPrefix(inner, "|") {
		inner = inner[1:]
		base++
	}
	cellStart, n := 0, 0
	escaped := false
	for j := 0; j < len(inner); j++ {
		switch c := inner[j]; {
		case escaped:
			escaped = false
		case c == '\\':
			escaped = true
		case c == '|':
			if n == i {
				return base + cellStart, base + j, true
			}
			n++
			cellStart = j + 1
		}
	}
	if n == i {
		return base + cellStart, base + len(inner), true
	}
	return 0, 0, false
}

// LightActivated reports whether a plan declares a scoped run that passes every Light-specific rule.
// The bench reads activation from here, so an ordinary plan, a detected defect, or a line that merely
// looks like a declaration is never a scoped run.
func LightActivated(doc string) bool {
	problems, declared := lightReport(strings.Split(doc, "\n"))
	return declared && len(problems) == 0
}

// lightDecl is a parsed `Light:` declaration: the target it names, the line it sits on, and the breaches
// its own shape owes. Whether the change was really bounded stays with the operator and the plan's
// reader, never with this check.
type lightDecl struct {
	target   string
	line     int
	problems []string
	found    bool
}

// lightReport returns every breach a declared scoped run owes, and whether the plan declares one at
// all. A plan that never claims to be scoped owes none of these rules.
func lightReport(lines []string) ([]string, bool) {
	d := lightDeclaration(lines)
	if !d.found {
		return nil, false
	}
	problems := d.problems
	if d.target != "" && !targetIsInEvidence(lines, d.target) {
		problems = append(problems, fmt.Sprintf("line %d: the Light declaration names target %s, which no Ranked-target row and no path:line citation corroborates", d.line, quote(d.target)))
	}
	layers := scanSection(lines, "Layer matrix")
	return append(problems, unscopedLayers(layers)...), true
}

// lightDeclaration reads the `Light:` header: the declared shape, a non-empty blast radius and
// non-empty touched classes. The classes are the declaration's own words; a binary can read that they
// are there, never that they are true. It reads the declaration line by line so a breach can name the
// line the declaration sits on.
func lightDeclaration(lines []string) lightDecl {
	for i, l := range lines {
		m := lightLineRe.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		line := i + 1
		shape := lightShapeRe.FindStringSubmatch(strings.TrimSpace(m[1]))
		if shape == nil {
			return lightDecl{line: line, found: true, problems: []string{
				fmt.Sprintf("line %d: the Light declaration must read `Light: <blast radius> · touches <classes>`", line)}}
		}
		target, classes := strings.TrimSpace(shape[1]), strings.TrimSpace(shape[2])
		var problems []string
		if target == "" || placeholder.MatchString(target) {
			problems = append(problems, fmt.Sprintf("line %d: the Light declaration names no blast radius", line))
			// Nothing to corroborate: the breach is reported once, not again as a target the plan
			// cannot vouch for.
			target = ""
		}
		if classes == "" || placeholder.MatchString(classes) {
			problems = append(problems, fmt.Sprintf("line %d: the Light declaration names no touched classes", line))
		}
		return lightDecl{target: target, line: line, problems: problems, found: true}
	}
	return lightDecl{}
}

// targetIsInEvidence corroborates a declared blast radius against what the plan already carries: an
// exact `Target` cell in the ranked targets, or a path the plan cites as path:line. Reading the claim
// back against the plan is all a binary can do; whether the target is bounded stays with the reader.
func targetIsInEvidence(lines []string, target string) bool {
	ranked := scanSection(lines, "Ranked targets")
	iTarget := columnIndex(ranked.header, "target")
	for _, r := range ranked.rows {
		if iTarget >= 0 && cell(r.cells, iTarget) == target {
			return true
		}
	}
	for _, cite := range pathCiteRe.FindAllString(strings.Join(lines, "\n"), -1) {
		if path, _, ok := strings.Cut(cite, ":"); ok && path == target {
			return true
		}
	}
	return false
}

// unscopedLayers enforces the one rule a `Light:` plan owes beyond the ordinary contract: a layer
// the run left out states why in its `Scope` cell, in a sentence rather than a keyword. Without it
// `Light:` is a label anyone can type, and the layer sweep's blind spot comes back unrecorded.
func unscopedLayers(layers tableScan) []string {
	iStatus := columnIndex(layers.header, "status")
	iScope := columnIndex(layers.header, "scope")
	var problems []string
	for _, r := range layers.rows {
		if !naStatus.MatchString(cell(r.cells, iStatus)) {
			continue
		}
		if cell(r.cells, iScope) == "" {
			problems = append(problems, fmt.Sprintf("line %d: layer %s is out of scope in a Light plan and its Scope cell is empty, so nothing records why it was left out", r.line, quote(cell(r.cells, 0))))
		}
	}
	return problems
}

// row is one markdown table data row: its cells and the line it sits on in the plan file. Carrying them
// together is the whole point — `path: problem` left the reader grepping for the row the message was
// about.
type row struct {
	line  int
	cells []string
}

// tableScan is what a region scan found. header is nil when the region carries no table at all. ended and
// resumed are the pair the old scanner hid: a line that is not a row closes the block, and a `|` line after
// it proves the table was cut in two. fenceLine records a fence the region ended inside.
type tableScan struct {
	header    []string
	head      int // 1-based line of the last heading row: the separator when one was read, else the header
	rows      []row
	ended     int    // 1-based line that closed the block, 0 when no line closed it
	endedText string // that line, unsanitised: it is plan text, so every quote of it goes through quote()
	resumed   int    // 1-based line of the first `|` line after the close, 0 when the block was not interrupted
	fenceLine int    // 1-based line an unclosed code fence opened at, 0 when no fence was left open
}

// scanSection reads the first table of a `## <name>` section.
func scanSection(lines []string, name string) tableScan {
	heading, end := sectionRegion(lines, name)
	if heading < 0 || end <= heading+1 {
		return tableScan{}
	}
	return scanTable(lines, heading+1, end)
}

// scanTable reads the table of lines[start:end] (0-based, end exclusive), carrying the line each row sits
// on. A blank line is skipped exactly like the separator row, so a blank inserted inside a table no longer
// drops every row under it. Once the block has closed, a `|` line is recorded as the proof that a table was
// cut. A fenced code block is documentation: an example table is never read as a row, or as the proof of a cut.
func scanTable(lines []string, start, end int) tableScan {
	const (
		beforeHeader = iota
		insideTable
		afterEnd
	)
	var s tableScan
	state := beforeHeader
	fence, fenceLine := "", 0
	for i := start; i < end && i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		if fence != "" {
			if strings.HasPrefix(t, fence) {
				fence, fenceLine = "", 0
			}
			continue
		}
		if marker := fenceMarker(t); marker != "" {
			fence, fenceLine = marker, i+1
			continue
		}
		if strings.HasPrefix(t, "###") {
			// A subheading with its own table is a legitimate next block even when explanatory prose already
			// ended the preceding table. Do not mistake that nested table for an interrupted continuation.
			if resumed, opens := tableUnderSubheading(lines, i+1, end); resumed != 0 && opens {
				break
			}
			if state == insideTable {
				// A subheading ends this block only when a table of its own starts there.
				if resumed, opens := tableUnderSubheading(lines, i+1, end); resumed != 0 && !opens {
					s.ended, s.endedText, s.resumed = i+1, lines[i], resumed
				}
				break
			}
		}
		switch {
		case t == "":
			continue
		case strings.HasPrefix(t, "|"):
			switch state {
			case beforeHeader:
				s.header, state, s.head = split(t), insideTable, i+1
			case insideTable:
				cells := split(t)
				switch {
				case isSeparator(cells):
					s.head = i + 1
				case !placeholder.MatchString(cell(cells, 0)):
					s.rows = append(s.rows, row{line: i + 1, cells: cells})
				}
			default:
				if s.resumed == 0 {
					s.resumed = i + 1
				}
			}
		default:
			if state == insideTable {
				s.ended, s.endedText, state = i+1, lines[i], afterEnd
			}
		}
	}
	if fence != "" {
		// Every line under the fence was skipped, so the table this region owes may be inside it.
		s.fenceLine = fenceLine
	}
	return s
}

// tableUnderSubheading reads what follows a `###` line inside a region: the first line that opens a markdown
// row, and whether that row is a table of its own — GFM's shape, a header row whose delimiter is adjacent —
// which is the boundary a subheading legitimately is. Prose and blank lines before the first pipe row belong
// to the subsection; anything else after it means the row belongs to the table the subheading cut.
func tableUnderSubheading(lines []string, start, end int) (resumed int, opens bool) {
	fence, row := "", 0
	for i := start; i < end && i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		if fence != "" {
			if strings.HasPrefix(t, fence) {
				fence = ""
			}
			continue
		}
		if marker := fenceMarker(t); marker != "" {
			fence = marker
			continue
		}
		if row == 0 {
			if !strings.HasPrefix(t, "|") {
				continue
			}
			row = i + 1
			continue
		}
		// A header row and its delimiter are adjacent, so any other line makes this row part of the
		// table the subheading cut.
		if !strings.HasPrefix(t, "|") || !isSeparator(split(t)) {
			return row, false
		}
		return row, true
	}
	return row, false
}

// fenceMarker returns the marker a line opens a code fence with — three backticks or three tildes — or "".
func fenceMarker(t string) string {
	switch {
	case strings.HasPrefix(t, "```"):
		return "```"
	case strings.HasPrefix(t, "~~~"):
		return "~~~"
	}
	return ""
}

// interruptedTable renders the breach a region leaves when part of it was never read, and the line to report
// it at. The text of the cutting line goes through quote(): it is plan text, not a sentence this package wrote.
func interruptedTable(section string, s tableScan) (int, string) {
	// A later pipe row after a non-pipe line proves the block was cut in two, whether or not a data row was
	// read before the cut: the rows under it were never read either way. Requiring a row before the cut hid
	// exactly the shape a subheading leaves behind — header, separator, `### Notes`, then the rows.
	if s.resumed != 0 {
		return s.ended, fmt.Sprintf("the %s table is interrupted at line %d by \"%s\", so the rows after it are never read (the next table row is at line %d)",
			section, s.ended, quote(s.endedText), s.resumed)
	}
	if s.fenceLine != 0 {
		return s.fenceLine, fmt.Sprintf("the %s table region ends inside a code fence opened at line %d, so nothing below it was read", section, s.fenceLine)
	}
	return 0, ""
}

// sectionRegion locates a `## <name>` section: its 0-based heading line and the exclusive end of its body,
// or (-1, -1) when the section is missing. A table may sit under a `###`, so the region spans to the next
// level-2 heading and the scan decides which part of it is a table.
func sectionRegion(lines []string, name string) (heading, end int) {
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if !strings.HasPrefix(t, "## ") || !strings.EqualFold(strings.TrimSpace(t[3:]), name) {
			continue
		}
		for j := i + 1; j < len(lines); j++ {
			if strings.HasPrefix(strings.TrimSpace(lines[j]), "## ") {
				return i, j
			}
		}
		return i, len(lines)
	}
	return -1, -1
}

// section and table are the readers gaps.go still uses. The Light rules read their tables through
// sectionRegion and scanTable instead, so a Light breach can name the row it blames; when the gaps sweep
// moves onto the same scanner these two go with it.

// section returns the body under "## <name>" up to the next level-2 heading.
func section(doc, name string) string {
	start, end, ok := sectionBounds(doc, name)
	if !ok {
		return ""
	}
	return doc[start:end]
}

// sectionBounds returns the byte range the body under "## <name>" occupies in doc, up to the next
// level-2 heading. The heading is matched exactly as section matched it, so the one locator serves both
// the readers and the writer: RecordDigest needs the offset, and Check and Ledger need only the text.
func sectionBounds(doc, name string) (start, end int, ok bool) {
	lines := strings.Split(doc, "\n")
	heading := -1
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "## ") && strings.EqualFold(strings.TrimSpace(strings.TrimPrefix(t, "## ")), name) {
			heading = i
			break
		}
	}
	if heading < 0 {
		return 0, 0, false
	}
	start = len(strings.Join(lines[:heading+1], "\n")) + 1
	if start > len(doc) {
		start = len(doc)
	}
	end = len(doc)
	for i := heading + 1; i < len(lines); i++ {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "## ") {
			end = len(strings.Join(lines[:i], "\n"))
			break
		}
	}
	if end < start {
		end = start
	}
	return start, end, true
}

// tableProblems reports every data row in the document whose cell count disagrees with its own table's
// header. A cell holding an unescaped `|` splits into several, so the row declares one thing and carries
// another, and every column to the right of the cut is read from the wrong cell. Each malformed row earns
// one breach, not one per extra cell. The rows table already skips, a separator or a placeholder, are
// skipped here too, so nothing is said about a line that is not a conclusion.
func tableProblems(doc string) []string {
	// Every table in the document is checked, not only the ones under a level-2 heading: an unescaped pipe
	// shifts the columns of a `###` subsection table exactly the same way. Each heading owns the block that
	// follows it, and that block ends at the next heading of any level — which is also where the scanner
	// ends a table written under a subheading.
	lines := strings.Split(doc, "\n")
	var problems []string
	for i, line := range lines {
		name, ok := headingName(strings.TrimSpace(line))
		if !ok {
			continue
		}
		end := len(lines)
		for j := i + 1; j < len(lines); j++ {
			if _, deeper := headingName(strings.TrimSpace(lines[j])); deeper {
				end = j
				break
			}
		}
		scan := scanTable(lines, i+1, end)
		if scan.header == nil {
			continue
		}
		for _, r := range scan.rows {
			if len(r.cells) != len(scan.header) {
				problems = append(problems, cellCountBreach(name, cell(r.cells, 0), len(r.cells), len(scan.header)))
			}
		}
	}
	return problems
}

// headingName returns the text of a markdown heading line and whether the line is a heading at all. A `#`
// that is not followed by a space is a tag, not a heading, so the two never read as each other.
func headingName(t string) (string, bool) {
	level := 0
	for level < len(t) && t[level] == '#' {
		level++
	}
	if level == 0 || level > 6 || level == len(t) || t[level] != ' ' {
		return "", false
	}
	return strings.TrimSpace(t[level:]), true
}

// cellCountBreach is the one breach a malformed row earns: it names the table, the row's first cell so the
// reader can find it, and both counts, then says plainly what the mismatch means. A row with more cells
// was cut by an unescaped `|`; a row with fewer is simply missing one.
func cellCountBreach(table, first string, cells, header int) string {
	where := "an unnamed table"
	if table != "" {
		where = "the " + table + " table"
	}
	if cells > header {
		return fmt.Sprintf("%s row %q has %d cells against the header's %d: an unescaped `|` splits a cell, so the row carries more than it declares", where, first, cells, header)
	}
	return fmt.Sprintf("%s row %q has %d cells against the header's %d: a cell is missing, so the row carries less than it declares", where, first, cells, header)
}

// table returns the data rows and the header of the first markdown table in a section.
func table(sec string) (rows [][]string, header []string) {
	for _, l := range strings.Split(sec, "\n") {
		t := strings.TrimSpace(l)
		if !strings.HasPrefix(t, "|") {
			// A blank line inside the section is not the end of its table. scanTable tolerates one, so stopping
			// here dropped rows the checker had just validated, and dropped them without saying so.
			if t != "" && header != nil {
				break
			}
			continue
		}
		cells := split(t)
		if header == nil {
			header = cells
			continue
		}
		if isSeparator(cells) || len(cells) == 0 || placeholder.MatchString(cell(cells, 0)) {
			continue
		}
		rows = append(rows, cells)
	}
	return rows, header
}

// split cuts a markdown row into cells. A backslash-escaped pipe belongs to the cell it sits in;
// splitting on it shifts every column to its right, so a crafted cell could move a layer's owner
// out of the column the report reads.
func split(line string) []string {
	line = strings.TrimPrefix(strings.TrimSuffix(strings.TrimSpace(line), "|"), "|")
	var parts []string
	var cur strings.Builder
	escaped := false
	for _, r := range line {
		switch {
		case escaped:
			if r != '|' {
				cur.WriteRune('\\')
			}
			cur.WriteRune(r)
			escaped = false
		case r == '\\':
			escaped = true
		case r == '|':
			parts = append(parts, strings.TrimSpace(cur.String()))
			cur.Reset()
		default:
			cur.WriteRune(r)
		}
	}
	if escaped {
		cur.WriteRune('\\')
	}
	return append(parts, strings.TrimSpace(cur.String()))
}

func isSeparator(cells []string) bool {
	for _, c := range cells {
		if c != "" && strings.Trim(c, "-: ") != "" {
			return false
		}
	}
	return true
}

func cell(row []string, i int) string {
	if i < 0 || i >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[i])
}

func columnIndex(header []string, name string) int {
	for i, h := range header {
		if strings.Contains(strings.ToLower(h), strings.ToLower(name)) {
			return i
		}
	}
	return -1
}
