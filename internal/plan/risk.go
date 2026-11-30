package plan

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	pathpkg "path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/alesierraalta/tsp/internal/citation"
	"github.com/alesierraalta/tsp/internal/gitdiff"
)

// riskVocabulary is the closed set of triggers a plan declares on its `Risk:` header lines, in the order every
// message lists it. It is the membership the checker enforces, so the words a plan may write and the words a
// refusal offers are the same list.
var riskVocabulary = []string{"data", "security", "contract", "concurrency", "delivery"}

// riskLineRe reads one plan-header declaration the way `Light:` and `Micro:` are read: the label at the start of
// one line and the words it carries. The whitespace class stays inside the line, so a match cannot start on the
// previous line and name the wrong line as the declaration's home.
var riskLineRe = regexp.MustCompile(`^[ \t]*Risk:[ \t]*(.*)$`)

// riskContractsName is the optional declaration a repository publishes, the same file and convention as
// `.tsp-arch.json`: data in the repository, the same answer for every session. It is optional, and a repository
// that declares nothing affects no plan.
const riskContractsName = ".tsp-contracts.json"

// riskContract is one published surface: the repository paths it covers, and who consumes it.
type riskContract struct {
	Paths     []string `json:"paths"`
	Publishes string   `json:"publishes"`
}

// riskDeclaredContracts is the whole declaration a repository publishes.
type riskDeclaredContracts struct {
	Contracts []riskContract `json:"contracts"`
}

// riskSection is one section a plan that declares a trigger owes: its heading, what it owes, and what it leaves
// unsaid when it exists but carries no content.
type riskSection struct {
	name, owes, empty string
}

// riskSections are the two sections a declared trigger owes, in the order a reader looks for them.
var riskSections = []riskSection{
	{"Revert", "the plan owes a Revert section that says how this change is undone", "the Revert section is empty or carries only placeholders: say how this change is undone"},
	{"Signal", "the plan owes a Signal section that says what tells us this change went wrong", "the Signal section is empty or carries only placeholders: say what tells us this change went wrong"},
}

// riskProblems is the plan rule that needs the repository around the plan: a change that declares one of the
// closed risk triggers owes a Revert section and a Signal section, and a change that reaches a path
// `.tsp-contracts.json` publishes triggers `contract` mechanically, so a consumed contract cannot be dropped by
// leaving the line out. A plan that declares no trigger and reaches no declared contract is unaffected.
func riskProblems(doc, dir, base string) []string {
	doc = maskRequest(doc)
	declared, problems := riskDeclaration(strings.Split(doc, "\n"))
	root, repository := riskRoot(dir)
	contracts, contractProblems := readRiskContracts(root)
	problems = append(problems, contractProblems...)
	if len(contracts) > 0 {
		reached, reviewProblems := riskReachesAContract(doc, root, repository, base, contracts)
		problems = append(problems, reviewProblems...)
		if reached {
			declared["contract"] = true
		}
	}
	triggers := riskTriggers(declared)
	if len(triggers) == 0 {
		return problems
	}
	return append(problems, riskSectionProblems(doc, triggers)...)
}

// riskDeclaration reads every `Risk:` line into the triggers it declares. The vocabulary is closed, so a word the
// plan invents and a trigger declared twice are refused against the line they sit on; `Risk: none` declares none.
func riskDeclaration(lines []string) (map[string]bool, []string) {
	declared := map[string]bool{}
	first := map[string]int{}
	var problems []string
	open, fenced := false, false
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "## ") {
			// The declaration lives in the plan header: a body sentence that happens to start with `Risk:` is
			// prose, and a fenced example is not a declaration.
			break
		}
		text, stillOpen := riskWithoutComments(line, open)
		open = stillOpen
		t := strings.TrimSpace(text)
		if fence := riskFence(t); fence != "" {
			fenced = !fenced
			continue
		}
		if fenced {
			continue
		}
		m := riskLineRe.FindStringSubmatch(t)
		if m == nil {
			continue
		}
		number := i + 1
		value := strings.TrimSpace(m[1])
		if value == "" {
			problems = append(problems, fmt.Sprintf("line %d: the Risk declaration names no trigger: write one or more of %s, or `none`", number, strings.Join(riskVocabulary, ", ")))
			continue
		}
		if strings.EqualFold(value, "none") {
			continue
		}
		for _, word := range strings.Split(value, ",") {
			trigger := strings.ToLower(strings.TrimSpace(word))
			if !slices.Contains(riskVocabulary, trigger) {
				problems = append(problems, fmt.Sprintf("line %d: Risk: \"%s\" is not a trigger: the vocabulary is %s, or `none`", number, quote(trigger), strings.Join(riskVocabulary, ", ")))
				continue
			}
			if at, seen := first[trigger]; seen {
				problems = append(problems, fmt.Sprintf("line %d: Risk: declares the trigger %s twice, already on line %d; a plan carries each trigger once", number, trigger, at))
				continue
			}
			first[trigger] = number
			declared[trigger] = true
		}
	}
	return declared, problems
}

// riskTriggers lists the declared triggers in vocabulary order, so one plan always reads the same way.
func riskTriggers(declared map[string]bool) []string {
	var triggers []string
	for _, trigger := range riskVocabulary {
		if declared[trigger] {
			triggers = append(triggers, trigger)
		}
	}
	return triggers
}

// riskSectionProblems holds a plan that declared a trigger to the two sections it owes. Every message names the
// triggers that applied, so the reader knows which declaration put the obligation there.
func riskSectionProblems(doc string, triggers []string) []string {
	lines := strings.Split(doc, "\n")
	label := "Risk: " + strings.Join(triggers, ", ") + ": "
	var problems []string
	for _, section := range riskSections {
		heading, end := sectionRegion(lines, section.name)
		if heading < 0 {
			problems = append(problems, label+section.owes)
			continue
		}
		if !riskSectionSaysSomething(lines[heading+1 : end]) {
			problems = append(problems, label+section.empty)
		}
	}
	return problems
}

// riskSectionSaysSomething reports whether a section body carries one line of content: not blank, not one of the
// plan's placeholders, and not a heading or an HTML comment, which say what to write rather than writing it.
func riskSectionSaysSomething(body []string) bool {
	open, fenced := false, false
	for _, line := range body {
		text, stillOpen := riskWithoutComments(line, open)
		open = stillOpen
		t := strings.TrimSpace(text)
		if fence := riskFence(t); fence != "" {
			// The opening fence's language token is structure, never the section's answer.
			fenced = !fenced
			continue
		}
		if t == "" || (!fenced && riskHeading(t)) {
			continue
		}
		if !placeholder.MatchString(t) {
			return true
		}
	}
	return false
}

// riskFence names the fence a line opens or closes, or the empty string. A fenced block is quoted material:
// it carries content, and a heading or comment inside it is not structure.
func riskFence(line string) string {
	for _, marker := range []string{"```", "~~~"} {
		if strings.HasPrefix(line, marker) {
			return marker
		}
	}
	return ""
}

// riskHeading reports whether a line is an ATX heading, the only kind of `#` line a section body carries
// instead of prose: a heading names what to write, so it is not the answer. A `#` that opens real content (
// an issue reference, a command comment) stays content.
func riskHeading(line string) bool {
	hashes := 0
	for hashes < len(line) && line[hashes] == '#' {
		hashes++
	}
	if hashes == 0 || hashes > 6 {
		return false
	}
	return hashes == len(line) || line[hashes] == ' ' || line[hashes] == '\t'
}

// riskWithoutComments drops the HTML comments the template ships as guidance, including the ones that span
// several lines. A comment says what to write, so it never counts as the section's answer.
func riskWithoutComments(line string, open bool) (string, bool) {
	for {
		if open {
			end := strings.Index(line, "-->")
			if end < 0 {
				return "", true
			}
			line = line[end+len("-->"):]
			open = false
			continue
		}
		start := strings.Index(line, "<!--")
		if start < 0 {
			return line, false
		}
		rest := line[start+len("<!--"):]
		if end := strings.Index(rest, "-->"); end >= 0 {
			line = line[:start] + rest[end+len("-->"):]
			continue
		}
		return line[:start], true
	}
}

// riskRoot is the plan's git worktree root, and whether there is one: a plan outside a repository has no
// changed files to read, so its citations are the whole answer.
func riskRoot(dir string) (string, bool) {
	root, err := gitdiff.Root(dir, nil)
	if err != nil {
		return dir, false
	}
	return root, true
}

// readRiskContracts reads the declaration at the plan's worktree root. An absent file publishes nothing; a file
// the checker cannot enforce is a named problem, because a typo there must not silently turn the rule off.
func readRiskContracts(root string) ([]riskContract, []string) {
	path := filepath.Join(root, riskContractsName)
	body, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, []string{fmt.Sprintf("%s could not be read: %v", path, err)}
	}
	var declared riskDeclaredContracts
	// A misspelled key would declare nothing and read as "no contract here", so the decoder refuses one instead
	// of ignoring it.
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	// A null document decodes into the zero value, which would read as "no contract here": the pointer keeps
	// that apart from a declaration that simply lists none.
	var shape struct {
		Contracts json.RawMessage `json:"contracts"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(body), &shape); err == nil {
		// The key has to carry an array: `null`, a string or a number would read as no contract at all.
		if len(shape.Contracts) == 0 || bytes.TrimSpace(shape.Contracts)[0] != '[' {
			return nil, []string{fmt.Sprintf("%s is not a valid declaration: its contracts key does not hold a list", path)}
		}
	}
	if err := decoder.Decode(&declared); err != nil {
		return nil, []string{fmt.Sprintf("%s is not a valid declaration: %v", path, err)}
	}
	// A second value or trailing text means the reader cannot tell which declaration the repository publishes, so
	// it is refused rather than half-read.
	if err := decoder.Decode(&struct{}{}); err == nil {
		return nil, []string{fmt.Sprintf("%s is not a valid declaration: it holds more than one JSON value", path)}
	} else if !errors.Is(err, io.EOF) {
		return nil, []string{fmt.Sprintf("%s is not a valid declaration: %v", path, err)}
	}
	for _, contract := range declared.Contracts {
		if len(contract.Paths) == 0 {
			return nil, []string{fmt.Sprintf("%s declares a contract with no path, so no change can be held to it", path)}
		}
		for _, declaredPath := range contract.Paths {
			// A path that normalises to nothing names the whole tree or nothing at all: either way the rule would
			// never fire, which is the silent pass this declaration exists to prevent.
			if riskPath(declaredPath) == "" {
				return nil, []string{fmt.Sprintf("%s declares a contract path %q that names nothing, so no change can be held to it", path, declaredPath)}
			}
		}
	}
	return declared.Contracts, nil
}

// riskReachesAContract reports whether a reviewed path sits under a declared contract, and names the problems the
// review left behind: a change the checker could not read is never read as "no reviewed path".
func riskReachesAContract(doc, root string, repository bool, base string, contracts []riskContract) (bool, []string) {
	reviewed, problems := riskReviewedPaths(doc, root, repository, base)
	for _, contract := range contracts {
		for _, declaredPath := range contract.Paths {
			prefix := riskPath(declaredPath)
			for path := range reviewed {
				if riskUnderContract(path, prefix) {
					return true, problems
				}
			}
		}
	}
	return false, problems
}

// riskReviewedPaths is what the change reviewed: the paths it touched against base, union the paths its Findings
// rows cite as path:line.
func riskReviewedPaths(doc, root string, repository bool, base string) (map[string]bool, []string) {
	paths := map[string]bool{}
	var problems []string
	if repository {
		changed, err := gitdiff.Changed(root, base, nil)
		if err != nil {
			label := "the working tree"
			if base != "" {
				label = "--base " + base
			}
			problems = append(problems, fmt.Sprintf("%s: the change could not be read, so no reviewed path can be held to a declared contract: %v", label, err))
		}
		for _, path := range changed {
			paths[riskPath(path)] = true
		}
	} else if base != "" {
		// A base names a change the checker cannot read here: reading it as "no changed file" would let a
		// contract-changing plan pass on its citations alone.
		problems = append(problems, fmt.Sprintf("--base %s: the change could not be read, so no reviewed path can be held to a declared contract: the plan is not inside a git worktree", base))
	}
	header, rows := Table(doc, "Findings")
	column := columnIndex(header, "finding")
	for _, row := range rows {
		for _, cite := range citation.Extract(cell(row, column)) {
			paths[riskPath(cite.Path)] = true
		}
	}
	return paths, problems
}

// riskPath turns a citation or a declared prefix into the repository path it names: a backslash reads as a
// separator, a leading ./ goes, and the trailing slash a directory prefix carries is not part of it.
func riskPath(path string) string {
	path = strings.ReplaceAll(strings.TrimSpace(path), `\`, "/")
	// An absolute path, a parent segment or the repository root itself names something outside the tree the
	// checker reads, so it normalises to nothing and the declaration is refused instead of matching no path.
	if path == "" || strings.HasPrefix(path, "/") || (len(path) > 1 && path[1] == ':') {
		return ""
	}
	path = pathpkg.Clean(path)
	if path == "." || path == ".." || strings.HasPrefix(path, "../") {
		return ""
	}
	return path
}

// riskUnderContract reports whether path is the declared path or inside it. The match is on whole segments, so
// `internal/plan-foo` is not under `internal/plan`.
func riskUnderContract(path, declared string) bool {
	return path == declared || strings.HasPrefix(path, declared+"/")
}
