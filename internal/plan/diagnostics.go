package plan

import (
	"fmt"
	"os"
	"regexp"
	"strings"
)

// PreExistingDiagnosticsSection names the section holding backed diagnostics for pre-existing findings.
const PreExistingDiagnosticsSection = "Pre-existing diagnostics"

const (
	preExistingDiagnosticsHeader = "| Finding id | Root cause | Prior TSP check | Prior TSP evidence | Issue decision | Issue evidence | Evidence id | Backing |"
	preExistingDiagnosticsSep    = "|---|---|---|---|---|---|---|---|"
)

// PriorTSPStatusList is the closed vocabulary for the Prior TSP check column.
const PriorTSPStatusList = "unseen-change, not-in-prior-run, no-prior-run, already-known"

// IssueDecisionList is the closed vocabulary for the Issue decision column.
const IssueDecisionList = "create-issue, already-tracked, wontfix, not-an-issue"

var (
	priorTSPStatuses = map[string]bool{
		"unseen-change":    true,
		"not-in-prior-run": true,
		"no-prior-run":     true,
		"already-known":    true,
	}
	issueDecisions = map[string]bool{
		"create-issue":    true,
		"already-tracked": true,
		"wontfix":         true,
		"not-an-issue":    true,
	}
	diagnosticPlaceholder = regexp.MustCompile(`^(?i)(?:todo|unknown|revisado)$`)
	barePreExistingCause  = regexp.MustCompile(`^(?i)(?:pre[- ]?existing|preexistente|base[- ]?only)$`)
)

// Diagnostic is one Pre-existing diagnostics row explaining a real failure unrelated to the current change.
type Diagnostic struct {
	Finding          string
	RootCause        string
	PriorTSP         string
	PriorTSPEvidence string
	IssueDecision    string
	IssueEvidence    string
	Evidence         string
	Backing          string
}

type diagnosticCols struct {
	findingID        int
	rootCause        int
	priorTSP         int
	priorTSPEvidence int
	issueDecision    int
	issueEvidence    int
	evidenceID       int
	backing          int
}

type findingSummary struct {
	id        string
	causality string
	line      int
}

type diagnosticsState struct {
	rowProblems []string
	validByID   map[string]bool
	interrupted string
}

// AddDiagnostic appends one Pre-existing diagnostics row under the plan lock and returns its 1-based line.
// If the plan has no Pre-existing diagnostics section yet, it creates one after ## Findings.
func AddDiagnostic(path string, d Diagnostic) (int, error) {
	if err := d.checkValues(); err != nil {
		return 0, err
	}
	target := canonicalPath(path)
	lock, err := LockPlanWithin(target, lockWait)
	if err != nil {
		return 0, err
	}
	defer UnlockPlan(lock)
	return addDiagnostic(target, d)
}

func addDiagnostic(path string, d Diagnostic) (int, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	lines := strings.Split(string(raw), "\n")

	if _, err := findingsTable(lines); err != nil {
		return 0, err
	}
	if err := checkFindingIsPreExisting(lines, d.Finding); err != nil {
		return 0, err
	}
	if err := checkEvidence(lines, d.Evidence); err != nil {
		return 0, err
	}

	nextLines, rowLine, err := insertDiagnosticRow(lines, d)
	if err != nil {
		return 0, err
	}
	candidate := strings.Join(nextLines, "\n")
	if problems := CheckDocument(candidate); len(problems) > 0 {
		return 0, fmt.Errorf("the row would not pass plan check: %s; the plan is unchanged", strings.Join(problems, "; "))
	}
	if err := writePlan(path, candidate); err != nil {
		return 0, err
	}
	return rowLine, nil
}

func displayCausality(c string) string {
	if c == "" {
		return "unknown"
	}
	return c
}

func checkFindingIsPreExisting(lines []string, findingID string) error {
	findings := findingsByID(lines)
	info, ok := findings[strings.ToLower(strings.TrimSpace(findingID))]
	if !ok {
		return fmt.Errorf("finding %s is not a row in ## Findings: add the finding with --causality pre-existing first", quote(findingID))
	}
	if info.causality != "pre-existing" {
		return fmt.Errorf("finding %s has causality %s, not pre-existing: diagnostics apply only to pre-existing findings", quote(findingID), quote(displayCausality(info.causality)))
	}
	return nil
}

func insertDiagnosticRow(lines []string, d Diagnostic) ([]string, int, error) {
	heading, end, count := diagnosticSectionRegion(lines)
	if count > 1 {
		return nil, 0, fmt.Errorf("the plan has repeated ## %s sections; resolve the duplicate before adding a row", PreExistingDiagnosticsSection)
	}
	if heading < 0 {
		return appendDiagnosticSection(lines, d)
	}
	table := scanTable(lines, heading+1, end)
	if table.header == nil {
		return nil, 0, fmt.Errorf("the %s section has no table, so the row has no columns to land in", PreExistingDiagnosticsSection)
	}
	if _, message := interruptedTable(PreExistingDiagnosticsSection, table); message != "" {
		return nil, 0, fmt.Errorf("%s; writing into a cut table is how rows get lost", message)
	}
	cols, missing := resolveDiagnosticColumns(table.header)
	if len(missing) > 0 {
		return nil, 0, fmt.Errorf("the %s header is missing required column(s): %s", PreExistingDiagnosticsSection, strings.Join(missing, ", "))
	}
	for _, r := range table.rows {
		existing := strings.Trim(cell(r.cells, cols.findingID), "`")
		if strings.EqualFold(existing, strings.TrimSpace(d.Finding)) {
			return nil, 0, fmt.Errorf("pre-existing diagnostic for %s is already row %d: this command never overwrites a diagnostic", quote(d.Finding), r.line)
		}
	}
	rowLine, err := d.renderRow(table.header, cols)
	if err != nil {
		return nil, 0, err
	}
	after := findingsEnd(table)
	return insertLine(lines, after, rowLine), after + 1, nil
}

func appendDiagnosticSection(lines []string, d Diagnostic) ([]string, int, error) {
	_, fEnd := sectionRegion(lines, "Findings")
	header := split(preExistingDiagnosticsHeader)
	cols, _ := resolveDiagnosticColumns(header)
	rowLine, err := d.renderRow(header, cols)
	if err != nil {
		return nil, 0, err
	}

	at := fEnd
	for at > 0 && strings.TrimSpace(lines[at-1]) == "" {
		at--
	}
	block := []string{
		"",
		"## " + PreExistingDiagnosticsSection,
		"",
		preExistingDiagnosticsHeader,
		preExistingDiagnosticsSep,
		rowLine,
	}
	rowIndex := at + len(block) // 1-based line number of rowLine
	if at < len(lines) && strings.TrimSpace(lines[at]) != "" {
		block = append(block, "")
	}

	out := make([]string, 0, len(lines)+len(block))
	out = append(out, lines[:at]...)
	out = append(out, block...)
	out = append(out, lines[at:]...)
	return out, rowIndex, nil
}

func (d Diagnostic) checkValues() error {
	fields := []struct{ flag, value string }{
		{"finding", d.Finding},
		{"root-cause", d.RootCause},
		{"prior-tsp", d.PriorTSP},
		{"prior-tsp-evidence", d.PriorTSPEvidence},
		{"issue-decision", d.IssueDecision},
		{"issue-evidence", d.IssueEvidence},
		{"evidence", d.Evidence},
		{"backing", d.Backing},
	}
	for _, f := range fields {
		if strings.ContainsAny(f.value, "\n\r") {
			return usagef("--%s carries a newline: a %s row is one line", f.flag, PreExistingDiagnosticsSection)
		}
	}
	if isDiagnosticPlaceholder(d.Finding) {
		return usagef("--finding %s is empty or a placeholder", quote(d.Finding))
	}
	if isDiagnosticPlaceholder(d.RootCause) {
		return usagef("--root-cause %s is empty or a placeholder: explain why the failure exists", quote(d.RootCause))
	}
	if isBarePreExistingRootCause(d.RootCause) {
		return usagef("--root-cause %s cannot be bare pre-existing: explain the concrete root cause", quote(d.RootCause))
	}
	if !priorTSPStatuses[strings.ToLower(strings.Trim(strings.TrimSpace(d.PriorTSP), "`"))] {
		return usagef("--prior-tsp %s is not one of: %s", quote(d.PriorTSP), PriorTSPStatusList)
	}
	if isDiagnosticPlaceholder(d.PriorTSPEvidence) {
		return usagef("--prior-tsp-evidence %s is empty or a placeholder: provide concrete prior-TSP check evidence", quote(d.PriorTSPEvidence))
	}
	if !issueDecisions[strings.ToLower(strings.Trim(strings.TrimSpace(d.IssueDecision), "`"))] {
		return usagef("--issue-decision %s is not one of: %s", quote(d.IssueDecision), IssueDecisionList)
	}
	if isDiagnosticPlaceholder(d.IssueEvidence) {
		return usagef("--issue-evidence %s is empty or a placeholder: record duplicate-check search, issue reference, or rationale", quote(d.IssueEvidence))
	}
	if isDiagnosticPlaceholder(d.Evidence) || len(evidenceIDs(d.Evidence)) == 0 {
		return usagef("--evidence %s is empty or a placeholder: cite an Evidence ledger row", quote(d.Evidence))
	}
	if isDiagnosticPlaceholder(d.Backing) {
		return usagef("--backing %s is empty or a placeholder: record concrete backing evidence", quote(d.Backing))
	}
	return nil
}

func (d Diagnostic) renderRow(header []string, cols diagnosticCols) (string, error) {
	cells := make([]string, len(header))
	cells[cols.findingID] = cellValue(d.Finding)
	cells[cols.rootCause] = cellValue(d.RootCause)
	cells[cols.priorTSP] = strings.ToLower(strings.Trim(strings.TrimSpace(d.PriorTSP), "`"))
	cells[cols.priorTSPEvidence] = cellValue(d.PriorTSPEvidence)
	cells[cols.issueDecision] = strings.ToLower(strings.Trim(strings.TrimSpace(d.IssueDecision), "`"))
	cells[cols.issueEvidence] = cellValue(d.IssueEvidence)
	cells[cols.evidenceID] = cellValue(d.Evidence)
	cells[cols.backing] = cellValue(d.Backing)

	line := "| " + strings.Join(cells, " | ") + " |"
	if got := len(split(line)); got != len(header) {
		return "", usagef("a value in the row shifts its columns: the row reads as %d cells where the header has %d", got, len(header))
	}
	return line, nil
}

func isDiagnosticPlaceholder(s string) bool {
	v := strings.TrimSpace(strings.Trim(strings.TrimSpace(s), "`"))
	return placeholder.MatchString(v) || diagnosticPlaceholder.MatchString(v)
}

func isBarePreExistingRootCause(s string) bool {
	v := strings.TrimSpace(strings.Trim(strings.TrimSpace(s), "`"))
	return barePreExistingCause.MatchString(v)
}

func resolveDiagnosticColumns(header []string) (diagnosticCols, []string) {
	cols := diagnosticCols{
		findingID:        columnIndex(header, "finding id"),
		rootCause:        columnIndex(header, "root cause"),
		priorTSP:         columnIndex(header, "prior tsp check"),
		priorTSPEvidence: columnIndex(header, "prior tsp evidence"),
		issueDecision:    columnIndex(header, "issue decision"),
		issueEvidence:    columnIndex(header, "issue evidence"),
		evidenceID:       columnIndex(header, "evidence id"),
		backing:          columnIndex(header, "backing"),
	}
	var missing []string
	for _, c := range []struct {
		idx  int
		name string
	}{
		{cols.findingID, "Finding id"},
		{cols.rootCause, "Root cause"},
		{cols.priorTSP, "Prior TSP check"},
		{cols.priorTSPEvidence, "Prior TSP evidence"},
		{cols.issueDecision, "Issue decision"},
		{cols.issueEvidence, "Issue evidence"},
		{cols.evidenceID, "Evidence id"},
		{cols.backing, "Backing"},
	} {
		if c.idx < 0 {
			missing = append(missing, c.name)
		}
	}
	return cols, missing
}

func preExistingDiagnosticProblems(lines []string) []string {
	return inspectPreExistingDiagnostics(lines).rowProblems
}

func preExistingOwedProblems(doc string) []string {
	lines := strings.Split(maskRequest(doc), "\n")
	return preExistingOwedFromState(lines, inspectPreExistingDiagnostics(lines))
}

func preExistingDiagnosticsGaps(g *Gaps, lines []string) {
	state := inspectPreExistingDiagnostics(lines)
	if state.interrupted != "" {
		g.InterruptedTables = append(g.InterruptedTables, state.interrupted)
	}
	g.PreExistingOwed = append(g.PreExistingOwed, preExistingOwedFromState(lines, state)...)
}

func preExistingOwedFromState(lines []string, state diagnosticsState) []string {
	var owed []string
	for _, f := range preExistingFindings(lines) {
		if !state.validByID[strings.ToLower(f.id)] {
			owed = append(owed, fmt.Sprintf("(line %d): %s — pre-existing finding has no valid row in %s (record with tsp plan add-diagnostic --finding %s ...)",
				f.line, quote(f.id), PreExistingDiagnosticsSection, quote(f.id)))
		}
	}
	return owed
}

func inspectPreExistingDiagnostics(lines []string) diagnosticsState {
	state := diagnosticsState{validByID: map[string]bool{}}
	heading, end, count := diagnosticSectionRegion(lines)
	if heading < 0 {
		return state
	}
	if count > 1 {
		state.rowProblems = append(state.rowProblems, PreExistingDiagnosticsSection+" section is repeated")
	}
	table := scanTable(lines, heading+1, end)
	if table.header == nil {
		state.rowProblems = append(state.rowProblems, fmt.Sprintf("line %d: %s has no table", heading+1, PreExistingDiagnosticsSection))
		return state
	}
	if line, message := interruptedTable(PreExistingDiagnosticsSection, table); message != "" {
		state.rowProblems = append(state.rowProblems, fmt.Sprintf("line %d: %s", line, message))
		state.interrupted = message
	}
	cols, missing := resolveDiagnosticColumns(table.header)
	if len(missing) > 0 {
		for _, col := range missing {
			state.rowProblems = append(state.rowProblems, fmt.Sprintf("line %d: %s has no %s column", table.head, PreExistingDiagnosticsSection, col))
		}
		return state
	}
	findings := findingsByID(lines)
	ledgerIDs := ledgerIDSet(lines)
	validateDiagnosticRows(&state, table, cols, findings, ledgerIDs, count > 1)
	return state
}

func validateDiagnosticRows(state *diagnosticsState, table tableScan, cols diagnosticCols, findings map[string]findingSummary, ledgerIDs map[string]bool, repeatedSection bool) {
	seen := map[string]int{}
	for _, r := range table.rows {
		id := strings.Trim(cell(r.cells, cols.findingID), "`")
		key := strings.ToLower(id)
		var errs []string
		if first, dup := seen[key]; dup {
			errs = append(errs, fmt.Sprintf("line %d: pre-existing diagnostic for %s repeats line %d", r.line, quote(id), first))
			delete(state.validByID, key)
		} else {
			seen[key] = r.line
		}
		errs = append(errs, diagnosticRowErrors(r, id, cols, findings, ledgerIDs)...)
		if len(errs) == 0 && len(r.cells) == len(table.header) && state.interrupted == "" && !repeatedSection {
			state.validByID[key] = true
		}
		state.rowProblems = append(state.rowProblems, errs...)
	}
}

func diagnosticRowErrors(r row, id string, cols diagnosticCols, findings map[string]findingSummary, ledgerIDs map[string]bool) []string {
	var errs []string
	errs = append(errs, diagnosticFindingError(r, id, findings)...)
	errs = append(errs, diagnosticRootCauseError(r, id, cols)...)
	errs = append(errs, diagnosticVocabAndBackingErrors(r, id, cols)...)
	errs = append(errs, diagnosticEvidenceErrors(r, id, cols, ledgerIDs)...)
	return errs
}

func diagnosticFindingError(r row, id string, findings map[string]findingSummary) []string {
	info, ok := findings[strings.ToLower(id)]
	if !ok {
		return []string{fmt.Sprintf("line %d: pre-existing diagnostic cites finding %s, which is not a row in Findings", r.line, quote(id))}
	}
	if info.causality != "pre-existing" {
		return []string{fmt.Sprintf("line %d: pre-existing diagnostic cites finding %s, whose causality is %s rather than pre-existing", r.line, quote(id), quote(displayCausality(info.causality)))}
	}
	return nil
}

func diagnosticRootCauseError(r row, id string, cols diagnosticCols) []string {
	rootCause := cell(r.cells, cols.rootCause)
	if isDiagnosticPlaceholder(rootCause) {
		return []string{fmt.Sprintf("line %d: pre-existing diagnostic %s requires a non-placeholder Root cause", r.line, quote(id))}
	}
	if isBarePreExistingRootCause(rootCause) {
		return []string{fmt.Sprintf("line %d: pre-existing diagnostic %s Root cause %s must explain why the failure exists, not just repeat pre-existing", r.line, quote(id), quote(rootCause))}
	}
	return nil
}

func diagnosticVocabAndBackingErrors(r row, id string, cols diagnosticCols) []string {
	var errs []string
	priorTSP := cell(r.cells, cols.priorTSP)
	if !priorTSPStatuses[strings.ToLower(strings.Trim(priorTSP, "`"))] {
		errs = append(errs, fmt.Sprintf("line %d: pre-existing diagnostic %s Prior TSP check %s must be one of: %s", r.line, quote(id), quote(priorTSP), PriorTSPStatusList))
	}
	if isDiagnosticPlaceholder(cell(r.cells, cols.priorTSPEvidence)) {
		errs = append(errs, fmt.Sprintf("line %d: pre-existing diagnostic %s requires non-placeholder Prior TSP evidence", r.line, quote(id)))
	}
	decision := cell(r.cells, cols.issueDecision)
	if !issueDecisions[strings.ToLower(strings.Trim(decision, "`"))] {
		errs = append(errs, fmt.Sprintf("line %d: pre-existing diagnostic %s Issue decision %s must be one of: %s", r.line, quote(id), quote(decision), IssueDecisionList))
	}
	if isDiagnosticPlaceholder(cell(r.cells, cols.issueEvidence)) {
		errs = append(errs, fmt.Sprintf("line %d: pre-existing diagnostic %s requires non-placeholder Issue evidence", r.line, quote(id)))
	}
	if isDiagnosticPlaceholder(cell(r.cells, cols.backing)) {
		errs = append(errs, fmt.Sprintf("line %d: pre-existing diagnostic %s requires non-placeholder Backing", r.line, quote(id)))
	}
	return errs
}

func diagnosticEvidenceErrors(r row, id string, cols diagnosticCols, ledgerIDs map[string]bool) []string {
	ev := cell(r.cells, cols.evidenceID)
	ids := evidenceIDs(ev)
	if isDiagnosticPlaceholder(ev) || len(ids) == 0 {
		return []string{fmt.Sprintf("line %d: pre-existing diagnostic %s cites no evidence row", r.line, quote(id))}
	}
	var errs []string
	for _, part := range ids {
		if !ledgerIDs[part] {
			errs = append(errs, fmt.Sprintf("line %d: pre-existing diagnostic %s cites evidence %s, which is not a row in the Evidence ledger", r.line, quote(id), quote(part)))
		}
	}
	return errs
}

func scanFindingSummaries(lines []string) []findingSummary {
	findings := scanSection(lines, "Findings")
	if findings.header == nil {
		return nil
	}
	iCausality := columnIndex(findings.header, "causality")
	out := make([]findingSummary, 0, len(findings.rows))
	for _, r := range findings.rows {
		causality := ""
		if iCausality >= 0 {
			causality = strings.ToLower(strings.Trim(cell(r.cells, iCausality), "`"))
		}
		out = append(out, findingSummary{
			id:        strings.Trim(cell(r.cells, 0), "`"),
			causality: causality,
			line:      r.line,
		})
	}
	return out
}

func findingsByID(lines []string) map[string]findingSummary {
	summaries := scanFindingSummaries(lines)
	out := make(map[string]findingSummary, len(summaries))
	for _, s := range summaries {
		out[strings.ToLower(s.id)] = s
	}
	return out
}

func preExistingFindings(lines []string) []findingSummary {
	var out []findingSummary
	for _, s := range scanFindingSummaries(lines) {
		if s.causality == "pre-existing" {
			out = append(out, s)
		}
	}
	return out
}

func ledgerIDSet(lines []string) map[string]bool {
	ledger := scanSection(lines, "Evidence ledger")
	ids := make(map[string]bool, len(ledger.rows))
	for _, r := range ledger.rows {
		ids[cell(r.cells, 0)] = true
	}
	return ids
}

func diagnosticSectionRegion(lines []string) (heading, end, count int) {
	heading, end = -1, len(lines)
	fence := ""
	for i, line := range lines {
		t := strings.TrimSpace(line)
		if updated, skip := stepFence(fence, t); skip {
			fence = updated
			continue
		}
		if !strings.HasPrefix(t, "## ") {
			continue
		}
		if heading >= 0 && end == len(lines) {
			end = i
		}
		if strings.EqualFold(strings.TrimSpace(t[3:]), PreExistingDiagnosticsSection) {
			count++
			if heading < 0 {
				heading = i
			}
		}
	}
	return
}

func stepFence(fence, trimmed string) (string, bool) {
	if fence != "" {
		if strings.HasPrefix(trimmed, fence) {
			return "", true
		}
		return fence, true
	}
	if marker := fenceMarker(trimmed); marker != "" {
		return marker, true
	}
	return "", false
}
