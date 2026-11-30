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
	"sort"
	"strings"

	"github.com/alesierraalta/tsp/internal/gitdiff"
)

// contractsName is the optional declaration a repository publishes: the paths other people consume, so a
// change under one owes the consumers it reaches. It follows .tsp-arch.json — data in the repository, the
// same answer for every session — and it is optional: a repository that declares nothing affects no plan.
const contractsName = ".tsp-contracts.json"

var (
	// One document-level line, `Consumers: <list>` or `Consumers: none — <the search that found none>`. The
	// label is read case-insensitively so a `consumers:` line cannot slip past the rule unread.
	consumersLineRe = regexp.MustCompile(`(?i)^[ \t]*Consumers:[ \t]*(.*)$`)
	consumersNoneRe = regexp.MustCompile(`(?i)^none\b`)
	// A citation carries the line it points at; the repository path is what the declaration is compared with.
	citeLineRe = regexp.MustCompile(`:\d+(?:-\d+)?$`)
)

// contract is one published surface: the repository paths it covers, and who consumes it.
type contract struct {
	Paths     []string `json:"paths"`
	Publishes string   `json:"publishes"`
}

// declaredContracts is the whole declaration a repository publishes.
type declaredContracts struct {
	Contracts []contract `json:"contracts"`
}

// consumerProblems is the one plan rule that needs the repository around the plan: a change to a published
// contract owes the consumers it reaches, named in one `Consumers:` line or stated as none with the search
// that supports it. A repository that declares no contract affects no plan, exactly as before.
func consumerProblems(doc, dir, base string) []string {
	root, repository := worktreeRoot(dir)
	declared, problems := readContracts(root)
	if len(declared.Contracts) == 0 {
		return problems
	}
	// The line is judged only by a plan that owes one: a plan whose change reaches no declared contract is
	// unaffected, exactly as a repository that declares nothing affects no plan.
	triggered, readProblems := missingConsumersProblems(doc, root, repository, base, declared)
	// A change the checker could not read is always reported: a satisfied Consumers: line answers the
	// contract, never the failure to inspect what the change touched.
	problems = append(problems, readProblems...)
	lineProblems, present := consumersLineProblems(doc)
	if len(triggered) == 0 {
		return problems
	}
	if present && len(lineProblems) == 0 {
		return problems
	}
	// A line that is there but malformed owes both answers: which contract triggered the rule, and what is
	// wrong with the line that was meant to satisfy it.
	return append(append(problems, triggered...), lineProblems...)
}

// worktreeRoot is the plan's git worktree root, and whether there is one: a plan outside a repository has no
// changed files to read, so its citations are the whole answer.
func worktreeRoot(dir string) (string, bool) {
	root, err := gitdiff.Root(dir, nil)
	if err != nil {
		return dir, false
	}
	return root, true
}

// readContracts reads the declaration at the plan's worktree root. An absent file publishes nothing; a file
// the checker cannot read is a named problem, because a typo there must not silently turn the rule off.
func readContracts(root string) (declaredContracts, []string) {
	path := filepath.Join(root, contractsName)
	body, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return declaredContracts{}, nil
		}
		return declaredContracts{}, []string{fmt.Sprintf("%s could not be read: %v", path, err)}
	}
	var declared *declaredContracts
	// A misspelled key would declare nothing and read as "no contract here", so the decoder refuses one
	// instead of ignoring it. The pointer keeps a bare `null` apart from a declaration that lists none.
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&declared); err != nil {
		return declaredContracts{}, []string{fmt.Sprintf("%s is not a valid declaration: %v", path, err)}
	}
	if declared == nil || declared.Contracts == nil {
		return declaredContracts{}, []string{fmt.Sprintf("%s is not a valid declaration: it carries no contracts list, so no rule can read it", path)}
	}
	// A second value or trailing text means the reader cannot tell which declaration the repository publishes.
	if err := decoder.Decode(&struct{}{}); err == nil {
		return declaredContracts{}, []string{fmt.Sprintf("%s is not a valid declaration: it holds more than one JSON value", path)}
	} else if !errors.Is(err, io.EOF) {
		return declaredContracts{}, []string{fmt.Sprintf("%s is not a valid declaration: %v", path, err)}
	}
	for _, contract := range declared.Contracts {
		if len(contract.Paths) == 0 {
			return declaredContracts{}, []string{fmt.Sprintf("%s declares a contract with no path, so no change can be held to it", path)}
		}
		for _, declaredPath := range contract.Paths {
			// A path that normalises to nothing names the whole tree or nothing at all: either way the rule
			// would never fire, which is the silent pass this declaration exists to prevent.
			if normalisePath(declaredPath) == "" {
				return declaredContracts{}, []string{fmt.Sprintf("%s declares a contract path %q that names nothing, so no change can be held to it", path, declaredPath)}
			}
		}
	}
	return *declared, nil
}

// consumersLineProblems reads the plan's one `Consumers:` line: only the first counts, so a later one is
// refused as ambiguous rather than read as a second answer.
func consumersLineProblems(doc string) ([]string, bool) {
	lines := strings.Split(maskRequest(doc), "\n")
	first := 0
	var problems []string
	for i, line := range lines {
		m := consumersLineRe.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if first > 0 {
			problems = append(problems, fmt.Sprintf("line %d: a second Consumers: line duplicates the one on line %d; the plan carries one, so a reader cannot tell which it owes", i+1, first))
			continue
		}
		first = i + 1
		problems = append(problems, consumersValueProblems(first, strings.TrimSpace(m[1]))...)
	}
	return problems, first > 0
}

// consumersValueProblems holds the line's words to the two forms it may take: a non-empty list of consumers,
// or `none` with the search that found none. `none` alone is a placeholder, and so is everything the rest of
// the checker already refuses as one.
func consumersValueProblems(line int, value string) []string {
	prefix := fmt.Sprintf("line %d: Consumers:", line)
	if value == "" {
		return []string{prefix + " names no consumer: write the consumers the change reaches, or `none` with the search that found none"}
	}
	if m := consumersNoneRe.FindString(value); m != "" {
		search, separated := noneSearch(value[len(m):])
		if !separated || search == "" || placeholder.MatchString(search) {
			return []string{prefix + " says none without the search that found none: write `none — <what you searched and what it returned>`"}
		}
		return nil
	}
	if placeholder.MatchString(value) {
		return []string{prefix + " is a placeholder: name the consumers the change reaches, or `none` with the search that found none"}
	}
	return nil
}

// noneSearch reads what follows `none`: the separator the plan used (an em dash, an en dash, an ASCII hyphen
// or a colon) and the search it records.
func noneSearch(rest string) (string, bool) {
	rest = strings.TrimSpace(rest)
	for _, sep := range []string{"—", "–", "-", ":"} {
		if after, found := strings.CutPrefix(rest, sep); found {
			return strings.TrimSpace(strings.TrimLeft(after, "—–-: ")), true
		}
	}
	return "", false
}

// missingConsumersProblems names the contracts this change reviews and the paths that triggered each one.
func missingConsumersProblems(doc, root string, repository bool, base string, declared declaredContracts) (missing, readProblems []string) {
	reviewed, readProblems := reviewedPaths(doc, root, repository, base)
	for _, contract := range declared.Contracts {
		for _, declaredPath := range contract.Paths {
			prefix := normalisePath(declaredPath)
			if prefix == "" {
				continue
			}
			var hits []string
			for path := range reviewed {
				if underContract(path, prefix) {
					hits = append(hits, path)
				}
			}
			if len(hits) == 0 {
				continue
			}
			sort.Strings(hits)
			missing = append(missing, fmt.Sprintf("Consumers: missing for the published contract %s (%s); the change reviews %s: name them or state none with the search that found none", declaredPath, contract.Publishes, strings.Join(hits, ", ")))
		}
	}
	return missing, readProblems
}

// reviewedPaths is what the change reviewed: the paths it touched against base, union the paths its Findings
// rows cite as path:line.
func reviewedPaths(doc, root string, repository bool, base string) (map[string]bool, []string) {
	paths := map[string]bool{}
	var problems []string
	if repository {
		changed, err := gitdiff.Changed(root, base, nil)
		if err != nil {
			label := "the working tree"
			if base != "" {
				label = "--base " + base
			}
			problems = append(problems, fmt.Sprintf("%s: the change could not be read: %v", label, err))
		}
		for _, path := range changed {
			paths[normalisePath(path)] = true
		}
	} else if base != "" {
		// A base names a change the checker cannot read here: reading it as "no changed file" would let a
		// contract-changing plan pass on its citations alone.
		problems = append(problems, fmt.Sprintf("--base %s: the change could not be read: the plan is not inside a git worktree", base))
	}
	header, rows := Table(doc, "Findings")
	column := columnIndex(header, "finding")
	for _, row := range rows {
		for _, cite := range pathCiteRe.FindAllString(cell(row, column), -1) {
			paths[normalisePath(cite)] = true
		}
	}
	return paths, problems
}

// normalisePath turns a citation or a declared prefix into the repository path it names: the :line goes, a
// leading ./ goes, and a backslash reads as a separator.
func normalisePath(path string) string {
	path = citeLineRe.ReplaceAllString(strings.ReplaceAll(strings.TrimSpace(path), `\`, "/"), "")
	if len(path) > 1 && path[1] == ':' {
		// A volume-qualified path names a file on a host, never a path inside this repository.
		return ""
	}
	// An absolute path, a parent segment or the repository root itself names something the reviewed set never
	// holds, so it normalises to nothing and the declaration that names it is refused rather than left inert.
	if path == "" || strings.HasPrefix(path, "/") {
		return ""
	}
	path = pathpkg.Clean(path)
	if path == "." || path == ".." || strings.HasPrefix(path, "../") {
		return ""
	}
	return path
}

// underContract reports whether path is the declared path or inside it. The match is on whole segments, so
// `internal/plan-foo` is not under `internal/plan`.
func underContract(path, declared string) bool {
	return path == declared || strings.HasPrefix(path, declared+"/")
}
