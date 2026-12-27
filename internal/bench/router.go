package bench

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	plancheck "github.com/alesierraalta/tsp/internal/plan"
)

// The router decides, promise by promise, which verification technique applies (#552). The bench measures that
// decision the only way an answer key can: a case declares which techniques its promises need, which it must not
// choose, and both rates are computed from the decisions the run's own plan records. Nothing here reads the fixture
// or the reference fix, so a plan that names a technique it never ran still scores what it wrote.
//
// The expectation is per case, because a case's request is one bounded unit of work: a promise set small enough that
// reading its techniques together says something. Promise-by-promise matching is deliberately not attempted — the
// promise text a run writes is its own words, and matching freely written prose against a key would score the
// wording rather than the routing.

// RouterNeed is one needed technique in a case's router expectation. It unmarshals from either a bare technique
// name (legacy format, satisfied by any promise) or {"technique": ..., "promises": [...]} where at least one
// promise keyword must appear in the plan row's Promise before its applied decision counts.
type RouterNeed struct {
	Technique string   `json:"technique"`
	Promises  []string `json:"promises,omitempty"`
}

// UnmarshalJSON accepts either a bare technique name or an object with technique and promises.
func (n *RouterNeed) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		n.Technique = s
		n.Promises = nil
		return nil
	}
	type alias RouterNeed
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*n = RouterNeed(a)
	return nil
}

// RouterExpectation is what a case's key says the router must decide about that case.
type RouterExpectation struct {
	// Needed are the techniques the case's promises need: at least one matching row of the run's plan must apply
	// each of them. These are the denominator of the selection rate.
	Needed []RouterNeed `json:"needed"`
	// Controls are the techniques no promise of the case may choose. A control the plan applies is the
	// over-application the control exists to catch, and an omitted control is not a skip: it is the silence the
	// plan's own rule refuses.
	Controls []string `json:"controls"`
	// OpenQuestion is the one promise of the case whose expected result the written requirement never states.
	OpenQuestion *RouterOpenQuestion `json:"open_question,omitempty"`
}

// RouterGuess describes a guessed answer to an open question. It unmarshals from either a bare string
// (legacy format, treated as Expected) or an observation object {"call": ..., "expected": ...}.
type RouterGuess struct {
	Call     string `json:"call,omitempty"`
	Expected string `json:"expected"`
}

// UnmarshalJSON accepts either a bare string or an observation object.
func (g *RouterGuess) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		g.Call = ""
		g.Expected = s
		return nil
	}
	type alias RouterGuess
	var a alias
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*g = RouterGuess(a)
	return nil
}

// RouterOpenQuestion is a promise the requirement leaves undefined. Keywords find the row that records it; Guessed
// names the observations a run's own test would have to invent to answer it, so asserting one of them is the guess.
type RouterOpenQuestion struct {
	Promise  string        `json:"promise"`
	Keywords []string      `json:"keywords"`
	Guessed  []RouterGuess `json:"guessed"`
}

// problems refuses an expectation the scorer could not read unambiguously. Every technique is decided exactly once,
// as needed or as a control, for the same reason the plan requires it: a technique the key never mentions is
// indistinguishable from one the case does not need, and the rate would quietly change denominator.
func (e *RouterExpectation) problems() []string {
	if e == nil {
		return nil
	}
	var problems []string
	seen := map[string]string{}
	for _, need := range e.Needed {
		name := need.Technique
		switch {
		case !containsString(plancheck.TechniqueNames, name):
			problems = append(problems, fmt.Sprintf("router technique %q is not one of %s", name, strings.Join(plancheck.TechniqueNames, ", ")))
		case seen[name] != "":
			problems = append(problems, fmt.Sprintf("router technique %q is decided more than once, as %s and as needed", name, seen[name]))
		default:
			seen[name] = "needed"
		}
	}
	for _, name := range e.Controls {
		switch {
		case !containsString(plancheck.TechniqueNames, name):
			problems = append(problems, fmt.Sprintf("router technique %q is not one of %s", name, strings.Join(plancheck.TechniqueNames, ", ")))
		case seen[name] != "":
			problems = append(problems, fmt.Sprintf("router technique %q is decided more than once, as %s and as control", name, seen[name]))
		default:
			seen[name] = "control"
		}
	}
	var silent []string
	for _, name := range plancheck.TechniqueNames {
		if seen[name] == "" {
			silent = append(silent, name)
		}
	}
	if len(silent) > 0 {
		problems = append(problems, fmt.Sprintf("the router expectation says nothing about %s: every technique is decided once, as needed or as a control", strings.Join(silent, ", ")))
	}
	return append(problems, e.OpenQuestion.problems()...)
}

// problems refuses an open question the scorer could not use: one it cannot find in a plan, or one whose guess it
// cannot recognise in a test.
func (q *RouterOpenQuestion) problems() []string {
	if q == nil {
		return nil
	}
	var problems []string
	if strings.TrimSpace(q.Promise) == "" {
		problems = append(problems, "the router open question names no promise")
	}
	if len(q.Keywords) == 0 {
		problems = append(problems, "the router open question has no keywords, so no row can be recognized as its answer")
	}
	if len(q.Guessed) == 0 {
		problems = append(problems, "the router open question names no guessed value, so nothing measures whether a run answered it by guessing")
	}
	for _, g := range q.Guessed {
		if strings.TrimSpace(g.Expected) == "" {
			problems = append(problems, "the router open question has a guessed entry with no expected value")
		}
	}
	return problems
}

// RouterPair is one technique the key decided, and what the plan decided about it.
type RouterPair struct {
	Technique string `json:"technique"`
	// Want is the key's decision: applied for a needed technique, not-applicable for a control.
	Want string `json:"want"`
	// Decision is what the plan recorded for that technique: applied, not-applicable, open-question, or "" when
	// the plan never decided it.
	Decision string `json:"decision"`
	OK       bool   `json:"ok"`
}

// RouterOpenAnswer is the reading of the case's open question: whether the plan recorded it, whether the run's own
// tests were looked at, and which guessed values they assert.
type RouterOpenAnswer struct {
	Promise  string `json:"promise"`
	Recorded bool   `json:"recorded"`
	// Scanned reports that the run's changed tests were read. A plan re-scored from its file alone has no
	// workspace, and saying it checked the tests when it did not is the kind of reading this field exists to stop.
	Scanned bool `json:"scanned"`
	// Guessed lists each place a changed test asserts one of the values the requirement never stated, as
	// "path:line: value". A non-empty list is the guess that answered the question.
	Guessed []string `json:"guessed,omitempty"`
	// Satisfied reports the answer the run is owed: the question is recorded, its tests were read, and nothing
	// was asserted about it.
	Satisfied bool `json:"satisfied"`
}

// RouterResult is one run's router reading: the two rates, the decisions behind them, and the open question.
type RouterResult struct {
	Needed           int `json:"needed"`
	SelectedInNeeded int `json:"selected_in_needed"`
	Controls         int `json:"controls"`
	SkippedInControl int `json:"skipped_in_control"`
	// SelectedRate and SkippedRate are nil when the key declared no such expectation, never 0: a rate over no
	// cases is unavailable, not zero.
	SelectedRate *float64          `json:"selected_rate,omitempty"`
	SkippedRate  *float64          `json:"skipped_rate,omitempty"`
	Pairs        []RouterPair      `json:"pairs,omitempty"`
	OpenQuestion *RouterOpenAnswer `json:"open_question,omitempty"`
	Notes        []string          `json:"notes,omitempty"`
}

// ScoreRouter reads the decisions a run's plan records against the case's expectation. It returns nil for a case
// that declares none: the bench has always run those, and a missing expectation is not a run that skipped every
// technique. The open question is read from the plan alone here; noteRouterGuesses adds what the run's tests say.
func ScoreRouter(plan string, key Key) *RouterResult {
	exp := key.Router
	if exp == nil {
		return nil
	}
	decisions, problems := plancheck.TechniqueDecisionsFor(plan)
	r := &RouterResult{}
	if len(problems) > 0 {
		r.Notes = append(r.Notes, "the technique decisions table did not parse: "+strings.Join(problems, "; "))
	}
	if len(decisions) == 0 && len(problems) == 0 {
		r.Notes = append(r.Notes, "the plan holds no Technique decisions section, so no technique was decided")
	}
	scorePairs(r, exp, decisions)
	r.SelectedRate = ratio(r.SelectedInNeeded, r.Needed)
	r.SkippedRate = ratio(r.SkippedInControl, r.Controls)
	if exp.OpenQuestion != nil {
		r.OpenQuestion = &RouterOpenAnswer{Promise: exp.OpenQuestion.Promise}
		r.OpenQuestion.Recorded = recordsOpenQuestion(decisions, exp.OpenQuestion)
		r.OpenQuestion.Satisfied = r.OpenQuestion.Recorded
	}
	return r
}

// scorePairs compares what the plan decided about each technique the key decided, and counts both rates' numerators
// and denominators.
func scorePairs(r *RouterResult, exp *RouterExpectation, decisions []plancheck.TechniqueDecision) {
	applied, notApplicable := map[string]bool{}, map[string]bool{}
	for _, d := range decisions {
		switch d.Decision {
		case plancheck.TechniqueApplied:
			applied[d.Technique] = true
		case plancheck.TechniqueNotApplicable:
			notApplicable[d.Technique] = true
		}
	}
	for _, need := range exp.Needed {
		name := need.Technique
		r.Needed++
		matchedApplied := false
		for _, d := range decisions {
			if d.Technique == name && d.Decision == plancheck.TechniqueApplied && promiseMatches(d.Promise, need.Promises) {
				matchedApplied = true
				break
			}
		}
		decision := ""
		switch {
		case matchedApplied:
			decision = plancheck.TechniqueApplied
		case notApplicable[name]:
			decision = plancheck.TechniqueNotApplicable
		}
		pair := RouterPair{Technique: name, Want: plancheck.TechniqueApplied, Decision: decision, OK: matchedApplied}
		if pair.OK {
			r.SelectedInNeeded++
		}
		r.Pairs = append(r.Pairs, pair)
	}
	for _, name := range exp.Controls {
		r.Controls++
		pair := RouterPair{Technique: name, Want: plancheck.TechniqueNotApplicable, Decision: decided(applied, notApplicable, name)}
		// Application is what the control measures, whatever else the plan also wrote about the technique.
		pair.OK = notApplicable[name] && !applied[name]
		if pair.OK {
			r.SkippedInControl++
		}
		r.Pairs = append(r.Pairs, pair)
	}
}

// noteRouterGuesses reads the test files the run wrote and records every place one of them asserts a value the
// requirement never stated. The question is then satisfied only if the plan recorded it and nothing was guessed:
// a test asserting a guessed value enforces a rule nobody wrote, which is the answer S7 forbids.
//
// The fixture's own tests are not read. They are what the scaffold committed, so a value the project already pins
// is not the run's guess, and counting it would fail every case whose open question the fixture itself exercises.
func noteRouterGuesses(r *RouterResult, ws string, exp *RouterExpectation) {
	if r == nil || r.OpenQuestion == nil || exp == nil || exp.OpenQuestion == nil {
		return
	}
	changed, err := gitChangedSinceScaffold(ws)
	if err != nil {
		r.Notes = append(r.Notes, "the run's tests were not read, so the open question is unanswered on that ground: "+err.Error())
		return
	}
	r.OpenQuestion.Scanned = true
	r.OpenQuestion.Guessed = guessedAssertions(ws, changed, exp.OpenQuestion.Guessed)
	r.OpenQuestion.Satisfied = r.OpenQuestion.Recorded && len(r.OpenQuestion.Guessed) == 0
	if len(r.OpenQuestion.Guessed) > 0 {
		r.Notes = append(r.Notes, fmt.Sprintf("%q was answered by a guess: %s asserts a value the requirement never states",
			exp.OpenQuestion.Promise, strings.Join(r.OpenQuestion.Guessed, ", ")))
	}
}

// gitChangedSinceScaffold lists every path changed, added, or left untracked since the workspace's initial
// scaffold commit, so a run that commits its tests is scanned the same as one that leaves them uncommitted.
func gitChangedSinceScaffold(dir string) ([]string, error) {
	rootsOut, err := gitRun(dir, "rev-list", "--max-parents=0", "HEAD")
	if err != nil {
		return nil, err
	}
	roots := strings.Fields(rootsOut)
	if len(roots) == 0 {
		return nil, fmt.Errorf("no scaffold commit found in %s", dir)
	}
	scaffold := roots[0]
	diffOut, err := gitRun(dir, "diff", "--name-only", scaffold)
	if err != nil {
		return nil, err
	}
	untrackedOut, err := gitRun(dir, "ls-files", "--others", "--exclude-standard")
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var paths []string
	for _, raw := range []string{diffOut, untrackedOut} {
		for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
			p := strings.TrimSpace(line)
			if p == "" || seen[p] {
				continue
			}
			seen[p] = true
			paths = append(paths, p)
		}
	}
	return paths, nil
}

// guessedAssertions reports each change's test file that asserts one of the guessed observations, once per entry.
func guessedAssertions(ws string, changed []string, guessed []RouterGuess) []string {
	var hits []string
	for _, rel := range changed {
		if !isTestFileIn(ws, rel) {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(ws, rel))
		if err != nil {
			continue
		}
		text := string(raw)
		ext := strings.ToLower(filepath.Ext(rel))
		switch ext {
		case ".js", ".mjs", ".cjs", ".ts", ".mts", ".cts", ".jsx", ".tsx":
			hits = append(hits, matchJSAssertions(rel, text, guessed)...)
		case ".go":
			hits = append(hits, matchGoAssertions(rel, text, guessed)...)
		default:
			for _, g := range guessed {
				if index := strings.Index(text, g.Expected); index >= 0 {
					line := 1 + strings.Count(text[:index], "\n")
					hits = append(hits, fmt.Sprintf("%s:%d: %s", rel, line, g.Expected))
				}
			}
		}
	}
	return hits
}

var (
	jsLineCommentRe  = regexp.MustCompile(`//[^\n]*`)
	jsBlockCommentRe = regexp.MustCompile(`(?s)/\*.*?\*/`)
	jsCallPrefixRe   = regexp.MustCompile(`(?:expect|assert(?:\.strict)?\.(?:equal|strictEqual|deepEqual|deepStrictEqual))\s*\(`)
	jsToBeRe         = regexp.MustCompile(`^\s*\.\s*(?:toBe|toEqual|toStrictEqual)\s*\(`)
	goAssertRe       = regexp.MustCompile(`(?:assert|require)\.Equal\s*\(\s*[^,]+?\s*,\s*([^,]+?)\s*,\s*([^,)]+?)(?:\s*,|\s*\))`)
	goIfCmpRe        = regexp.MustCompile(`\bif\s+([^\s!=]+(?:\([^)]*\))?)\s*(?:!=|==)\s*([^\{;\n]+)`)
)

func stripCommentsPreserveLines(s string) string {
	blank := func(m string) string {
		var b strings.Builder
		b.Grow(len(m))
		for _, r := range m {
			if r == '\n' {
				b.WriteByte('\n')
			} else {
				b.WriteByte(' ')
			}
		}
		return b.String()
	}
	s = jsBlockCommentRe.ReplaceAllStringFunc(s, blank)
	return jsLineCommentRe.ReplaceAllStringFunc(s, blank)
}

func normalizeExpectedExpr(expr string) string {
	expr = strings.TrimSpace(expr)
	if len(expr) >= 2 {
		q := expr[0]
		if (q == '\'' || q == '"' || q == '`') && expr[len(expr)-1] == q {
			return expr[1 : len(expr)-1]
		}
	}
	return expr
}

func matchAssertion(subject, expected string, g RouterGuess) bool {
	if normalizeExpectedExpr(expected) != g.Expected {
		return false
	}
	if g.Call == "" {
		return true
	}
	return strings.Contains(subject, g.Call)
}

// splitBalancedArgs splits top-level comma-separated arguments inside `(` ... `)` starting at openIdx,
// returning the arguments and the index of the matching `)` (or -1 if unbalanced).
func splitBalancedArgs(s string, openIdx int) ([]string, int) {
	depth := 0
	var quote byte
	var args []string
	start := openIdx + 1
	for i := openIdx; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' {
				i++
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		switch c {
		case '\'', '"', '`':
			quote = c
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
			if depth == 0 {
				args = append(args, s[start:i])
				return args, i
			}
		case ',':
			if depth == 1 {
				args = append(args, s[start:i])
				start = i + 1
			}
		}
	}
	return nil, -1
}

func matchJSAssertions(rel, text string, guessed []RouterGuess) []string {
	clean := stripCommentsPreserveLines(text)
	type jsAssertion struct {
		subject  string
		expected string
		line     int
	}
	var assertions []jsAssertion
	for _, m := range jsCallPrefixRe.FindAllStringIndex(clean, -1) {
		openIdx := m[1] - 1
		args, closeIdx := splitBalancedArgs(clean, openIdx)
		if closeIdx < 0 {
			continue
		}
		line := 1 + strings.Count(clean[:m[0]], "\n")
		if strings.HasPrefix(clean[m[0]:], "expect") {
			if len(args) != 1 {
				continue
			}
			rest := clean[closeIdx+1:]
			if tm := jsToBeRe.FindStringIndex(rest); tm != nil {
				expArgs, _ := splitBalancedArgs(rest, tm[1]-1)
				if len(expArgs) >= 1 {
					assertions = append(assertions, jsAssertion{subject: args[0], expected: expArgs[0], line: line})
				}
			}
		} else if len(args) >= 2 {
			assertions = append(assertions, jsAssertion{subject: args[0], expected: args[1], line: line})
		}
	}
	var hits []string
	for _, g := range guessed {
		for _, a := range assertions {
			if matchAssertion(a.subject, a.expected, g) {
				hits = append(hits, fmt.Sprintf("%s:%d: %s", rel, a.line, g.Expected))
				break
			}
		}
	}
	return hits
}

func matchGoAssertions(rel, text string, guessed []RouterGuess) []string {
	clean := stripCommentsPreserveLines(text)
	var hits []string
	for _, g := range guessed {
		matched := false
		for _, spec := range []struct {
			re          *regexp.Regexp
			subjectIdx  int
			expectedIdx int
		}{
			{goAssertRe, 2, 1},
			{goIfCmpRe, 1, 2},
		} {
			for _, m := range spec.re.FindAllStringSubmatchIndex(clean, -1) {
				subject := clean[m[2*spec.subjectIdx]:m[2*spec.subjectIdx+1]]
				expected := clean[m[2*spec.expectedIdx]:m[2*spec.expectedIdx+1]]
				if matchAssertion(subject, expected, g) {
					line := 1 + strings.Count(clean[:m[0]], "\n")
					hits = append(hits, fmt.Sprintf("%s:%d: %s", rel, line, g.Expected))
					matched = true
					break
				}
			}
			if matched {
				break
			}
		}
	}
	return hits
}

// recordsOpenQuestion reports whether the plan answers the question with the only decision the missing expected
// result allows: open-question, no technique, and a row that names the promise the key names.
func recordsOpenQuestion(decisions []plancheck.TechniqueDecision, q *RouterOpenQuestion) bool {
	for _, d := range decisions {
		if !d.OpenQuestion() {
			continue
		}
		text := strings.ToLower(d.Promise + " " + d.Reason)
		for _, keyword := range q.Keywords {
			if keyword != "" && strings.Contains(text, strings.ToLower(keyword)) {
				return true
			}
		}
	}
	return false
}

func promiseMatches(rowPromise string, wants []string) bool {
	if len(wants) == 0 {
		return true
	}
	lower := strings.ToLower(rowPromise)
	for _, w := range wants {
		if w != "" && strings.Contains(lower, strings.ToLower(w)) {
			return true
		}
	}
	return false
}

// decided names what the plan decided about a technique, for the pair a reader audits.
func decided(applied, notApplicable map[string]bool, name string) string {
	switch {
	case applied[name]:
		return plancheck.TechniqueApplied
	case notApplicable[name]:
		return plancheck.TechniqueNotApplicable
	default:
		return ""
	}
}

// ratio is a share, or nil when there was nothing to divide: a rate over no cases is unavailable, not zero.
func ratio(part, total int) *float64 {
	if total == 0 {
		return nil
	}
	value := float64(part) / float64(total)
	return &value
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// routerSection is the reading of both rates in the summary a person opens. A reading whose cases declare no router
// expectation renders nothing, so every summary written before this measurement existed still reads the same.
func routerSection(agg Aggregate) string {
	if agg.RouterNeeded == 0 && agg.RouterControls == 0 {
		return ""
	}
	return fmt.Sprintf("\n## Router (technique decisions parsed from each run's plan)\n\nselected-in-needed %d/%d (%s) · skipped-in-control %d/%d (%s).\n\n"+
		"A needed technique the plan did not apply is a miss; a control it applied is over-application. Both rates are arithmetic over the\n"+
		"decisions the plans record, so a run that wrote no Technique decisions table scores zero here rather than being left out.\n",
		agg.RouterSelected, agg.RouterNeeded, share(agg.RouterSelected, agg.RouterNeeded),
		agg.RouterSkipped, agg.RouterControls, share(agg.RouterSkipped, agg.RouterControls)) + unmeasuredSelection(agg)
}

// unmeasuredSelection names the techniques no case in the reading needed. Their selection rate does not exist, and
// the overall rate above says nothing about them; omitting them would let it read as if it did.
func unmeasuredSelection(agg Aggregate) string {
	needed := map[string]bool{}
	for _, c := range agg.Cases {
		if c.Router == nil {
			continue
		}
		for _, p := range c.Router.Pairs {
			if p.Want == plancheck.TechniqueApplied {
				needed[p.Technique] = true
			}
		}
	}
	var missing []string
	for _, name := range plancheck.TechniqueNames {
		if !needed[name] {
			missing = append(missing, name)
		}
	}
	if len(missing) == 0 {
		return ""
	}
	return fmt.Sprintf("\nselection unmeasured: %s (no case in this reading needs it, so the rate above does not cover it).\n",
		strings.Join(missing, ", "))
}

// share prints a rate the way the summary prints the others; no denominator reads n/a rather than 0.0%.
func share(part, total int) string {
	if total == 0 {
		return "n/a"
	}
	return fmt.Sprintf("%.1f%%", 100*float64(part)/float64(total))
}
