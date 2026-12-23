// tsp is a deterministic companion for the testing discipline: it installs the skills,
// wires the Stop hook that keeps them invoked, and reports what the environment can do.
package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/alesierraalta/tsp/internal/admit"
	"github.com/alesierraalta/tsp/internal/bench"
	"github.com/alesierraalta/tsp/internal/citation"
	"github.com/alesierraalta/tsp/internal/evidence"
	"github.com/alesierraalta/tsp/internal/plan"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// exitArtifact is what the CLI returns when its machine-readable output could not be written: the run

// sandboxImageDefault is the smallest official Go image that satisfies this module's `go 1.26` directive. It
// is a default and not a decision: the image a row needs is the image its command needs, so --sandbox-image
// and the repository's sandboxImage declaration exist, and the default only spares the common case a flag.
// The default itself stays on the alpine image: changing it would move every existing sandbox pin at once.
const sandboxImageDefault = "golang:1.26-alpine"

// sandboxRunner returns a runner that observes one command inside a container. mount is how the container sees
// dir, and it is what decides how narrow the confinement is: with a read-only mount a write lands on the mount
// instead of the working tree, while a replay's writable mount is a copy this tool owns and never the tree the
// user is looking at. The network is gone in both. It is the only confinement this tool offers, and the command
// inside it is still arbitrary code.
//
// The invocation was measured rather than guessed, and three of its parts are load-bearing:
//   - `--tmpfs /tmp:exec`: Docker mounts a tmpfs noexec by default, and Go then dies with
//     `fork/exec ...: permission denied`, which reads like a repository permission bug rather than a sandbox one.
//   - a writable `GOCACHE`: the build cache is written on every run, and the image's own cache directory sits
//     behind --read-only. `GOTMPDIR` was measured unnecessary.
//   - `-v <dir>:/w:<mount>` with `-w /w`: the command needs the tree, and the tree is the thing that must not
//     change.
//   - `--quiet`: an image pulled on first use prints its progress into the same buffer as the command, so the
//     first run's output would differ from the second and every row would read as unstable.
//   - a writable user home: `--read-only` covers /root, so HOME and XDG_CACHE_HOME both point at the
//     tmpfs at /tmp and the two directories are created before the row's command runs. Without this a
//     row that writes a per-user cache (the plan lock) or a HOME config refuses in the sandbox and
//     only in it, and the operator had to set env by hand to admit it.
//
// `--read-only` and `--network none` do not change whether a command passes; they are exactly the isolation this
// mode claims, so they are asserted here rather than relied on to make anything work.
//
// Every observation also runs under sandboxDefaults: memory, cpu, pids, open files, shared memory, /tmp and
// a replay's workspace are bounded, the container confirms those bounds before the row's command starts, and
// output above the bound or a passed deadline stops the run and removes its container (sandbox_bounds.go).
func sandboxRunner(image, mount string) admit.Runner {
	return func(ctx context.Context, dir, command string) (string, error) {
		return runSandboxWithin(ctx, dir, image, mount, command, sandboxDefaults, sandboxContainerPaths, "docker")
	}
}

// sandboxArgs is docker's full argument vector for one observation, split out from the run above so the
// confinement and the environment are testable without a container: what the row's command sees inside
// the sandbox is a property of this vector alone. A dir that is not absolute is refused here, before
// docker starts, because the mount path is the tree the container is given.
func sandboxArgs(dir, image, mount, command string) ([]string, error) {
	return sandboxArgsWithin(dir, image, mount, command, sandboxDefaults, sandboxContainerPaths, sandboxContainerName())
}

// sandboxRefusal names why a sandboxed command produced no observation. Three of these are about the sandbox
// and not about the row, and they are told apart by the text Docker and the container emit, because neither
// reports a machine-readable code for them. That is a heuristic and it is declared as one: naming the common
// failures is worth more than a generic command-failed that sends the reader to the row, as long as what the
// reader is told is what was observed. One more needs no heuristic at all: a docker that never started arrives
// as an *exec.Error, and reading that as a failing command would send the reader to the row for a machine that
// has no container runtime.
//
// One failure has no signal at all and is not invented here: a command that needs a service on this machine
// fails inside the container with an empty stderr, which is indistinguishable from a test that simply failed.
func sandboxRefusal(image, output string, err error) error {
	// A sandbox that never started is about the sandbox, not about the row: exec reports a binary it could not
	// find or start as an *exec.Error, and a docker that ran and failed as an *exec.ExitError, so the two are
	// told apart by type rather than by reading a message.
	var start *exec.Error
	if errors.As(err, &start) {
		return evidence.Refusal{
			Reason: evidence.ReasonMisconfigured,
			Detail: fmt.Sprintf("the sandbox could not start: %v; every row is observed in a container in this mode, so check that docker is installed and on PATH", err),
		}
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 125 {
		return evidence.Refusal{
			Reason: evidence.ReasonMisconfigured,
			Detail: fmt.Sprintf("the sandbox could not start a container: %v; docker run itself failed, so check that the daemon is reachable and that the image %q can be pulled (its own message is above)", err, image),
		}
	}
	switch {
	case strings.Contains(output, "Read-only file system"):
		return evidence.Refusal{
			Reason: evidence.ReasonSandboxReadOnly,
			Detail: "the command tried to write inside the working tree, which the sandbox mounts read-only; a row that writes is not admissible in this mode, and the write did not reach this machine",
		}
	case strings.Contains(output, "fork/exec") && strings.Contains(output, "permission denied"):
		return evidence.Refusal{
			Reason: evidence.ReasonMisconfigured,
			Detail: "the container could not execute the binary it built: this sandbox's own configuration mounts a tmpfs without exec, which is not a statement about the row",
		}
	case strings.Contains(output, "no such host"), strings.Contains(output, "bad address"),
		strings.Contains(output, "network is unreachable"), strings.Contains(output, "dial tcp"),
		strings.Contains(output, "connection refused"), strings.Contains(output, "Temporary failure in name resolution"):
		return evidence.Refusal{
			Reason: evidence.ReasonNoNetwork,
			Detail: "the command needed the network, which the sandbox removes; a row that reaches out or dials a service is not admissible in this mode",
		}
	}
	return err
}

// admitCommandProblem is evidence.CheckAdmitCommand under a name runPlan's --evidence flag does not shadow.
func admitCommandProblem(id, admit string) (reason, detail string) {
	return evidence.CheckAdmitCommand(id, admit)
}

// runBenchGate refuses to call a run good when it measured nothing, lost recall it used to have, or
// spent more than the operator allowed. Every floor is the operator's: the package only compares.
func runBenchGate(args []string) int {
	gate, results, err := parseGateArgs(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, "bench gate:", err)
		return 2
	}
	verdict, err := bench.Judge(results, gate)
	if err != nil {
		fmt.Fprintln(os.Stderr, "bench gate:", err)
		return 2
	}
	for _, reason := range verdict.Reasons {
		fmt.Println("bench gate:", reason)
	}
	if !verdict.Passed {
		return 1
	}
	fmt.Printf("bench gate: recall %.3f over %d defect(s), cost %.4f\n", verdict.Recall, verdict.Defects, verdict.CostUSD)
	return 0
}

// parseGateArgs reads the floors an operator set and the one run they judge. Every floor is optional
// except the run itself, because a gate with no threshold still refuses a run that measured nothing.
func parseGateArgs(args []string) (bench.Gate, string, error) {
	var gate bench.Gate
	var results string
	for i := 0; i < len(args); i++ {
		flag := args[i]
		if flag == "--skill-versions" {
			gate.SkillVersions = true
			continue
		}
		if flag != "--baseline" && flag != "--min-recall" && flag != "--max-regression" && flag != "--max-cost-usd" {
			if results != "" {
				return gate, "", fmt.Errorf("takes one results directory, got %q and %q", results, flag)
			}
			results = flag
			continue
		}
		if i+1 >= len(args) {
			return gate, "", fmt.Errorf("%s needs a value", flag)
		}
		value := args[i+1]
		i++
		if flag == "--baseline" {
			gate.BaselineDir = value
			continue
		}
		number, err := strconv.ParseFloat(value, 64)
		if err != nil {
			return gate, "", fmt.Errorf("%s needs a number, got %q", flag, value)
		}
		switch flag {
		case "--min-recall":
			gate.MinRecall = number
		case "--max-regression":
			gate.MaxRegression = number
		case "--max-cost-usd":
			gate.MaxCostUSD = number
		}
	}
	if results == "" {
		return gate, "", errors.New("needs a results directory: [--baseline <dir>] [--min-recall <f>] [--max-regression <f>] [--max-cost-usd <f>] [--skill-versions] <results>")
	}
	return gate, results, nil
}

// unrecordedReportCitations reads the report (a file, or - for stdin) and the plan, and names every production
// path:line the report cites that no Findings row records.
func unrecordedReportCitations(planPath, reportPath string) ([]string, error) {
	var data []byte
	var err error
	if reportPath == "-" {
		data, err = io.ReadAll(os.Stdin)
	} else {
		data, err = os.ReadFile(reportPath)
	}
	if err != nil {
		return nil, fmt.Errorf("read report: %w", err)
	}
	planText, err := os.ReadFile(planPath)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, c := range plan.UnrecordedCitations(string(planText), string(data)) {
		out = append(out, fmt.Sprintf("report cites %s:%d, which no Findings row records: add it with tsp plan add-finding or drop it from the report", c.Path, c.First))
	}
	return out, nil
}

// pinProblems runs the test each settled Findings row names as its witness and refuses the row whose test passes:
// a pinning test that passes on the defective code is a check of nothing, and a row that claims one claims more
// than it has (#385). A witness that cannot be run is named rather than counted as red.
func pinProblems(planPath string) []string {
	data, err := os.ReadFile(planPath)
	if err != nil {
		return []string{"read the plan: " + err.Error()}
	}
	header, rows := plan.Table(string(data), "Findings")
	testCol, statusCol := findingsColumn(header, "pinning test"), findingsColumn(header, "status")
	if testCol < 0 || statusCol < 0 {
		return nil
	}
	root := witnessRoot(planPath)
	var problems []string
	for _, r := range rows {
		if len(r) <= testCol || len(r) <= statusCol {
			continue
		}
		status := strings.ToLower(strings.TrimSpace(r[statusCol]))
		if status != "confirmed" && status != "fixed" {
			continue
		}
		cell := strings.Trim(strings.TrimSpace(r[testCol]), "`")
		if cell == "" || cell == "-" || cell == "—" {
			continue
		}
		id := ""
		if len(r) > 0 {
			id = strings.Trim(strings.TrimSpace(r[0]), "`")
		}
		argv, err := witnessCommand(root, cell)
		if err != nil {
			problems = append(problems, fmt.Sprintf("finding %s names the witness %s, which cannot be run: %v", id, cell, err))
			continue
		}
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		unrunnable := strings.Contains(string(out), "build failed") || strings.Contains(string(out), "cannot find package") || strings.Contains(string(out), "no such file")
		switch {
		case unrunnable:
			problems = append(problems, fmt.Sprintf("finding %s names the witness %s, which cannot be run: %s", id, cell, firstLine(string(out))))
		case status == "confirmed" && err == nil:
			// A confirmed defect is still on this code, so its witness has to fail: one that passes pins nothing.
			// The row stays refused either way, and the remedy is the one writer that may move its verdict: a
			// repaired defect is settled to fixed, a status the vocabulary carries, unlike the "unconfirmed"
			// this message used to name (#509).
			problems = append(problems, fmt.Sprintf("finding %s claims %s as its witness, but it passes on this code, so it pins nothing: if the defect was repaired, settle the row with `tsp plan settle --id %s --status fixed`; otherwise make the test fail for the reason the finding names", id, cell, id))
		case status == "fixed" && err != nil:
			// A fixed defect is gone, so its witness has to pass: one that fails says the repair did not hold.
			problems = append(problems, fmt.Sprintf("finding %s is fixed, but its witness %s fails on this code: the repair did not hold, or the row names the wrong test", id, cell))
		}
	}
	return problems
}

// findingsColumn finds a Findings column by its header, so a row can be read without depending on its position.
func findingsColumn(header []string, name string) int {
	for i, h := range header {
		lower := strings.ToLower(strings.TrimSpace(h))
		if lower == name || strings.HasPrefix(lower, name+" ") || strings.HasPrefix(lower, name+" (") {
			return i
		}
	}
	return -1
}

// witnessCommand is the argument vector that runs one witness named as "<test file> :: <test name>". The test name
// travels as one argument, never through a shell.
// witnessRoot is where a row's repository-relative witness runs from. Every row in this repository
// names its witness from the repository root, so the plan's own directory is the wrong place to look:
// resolving there reports every row unrunnable and the check can never run one. A relative plan path
// is relative to the directory the command runs in; an absolute one is anchored at its git root.
func witnessRoot(planPath string) string {
	if !filepath.IsAbs(planPath) {
		return "."
	}
	dir := filepath.Dir(planPath)
	if out, err := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel").Output(); err == nil {
		if root := strings.TrimSpace(string(out)); root != "" {
			return root
		}
	}
	return dir
}

func witnessCommand(root, cell string) ([]string, error) {
	parts := strings.Split(cell, "::")
	if len(parts) != 2 {
		return nil, fmt.Errorf("a witness is written as <test file> :: <test name>")
	}
	path := strings.Trim(strings.TrimSpace(parts[0]), "`")
	name := strings.Trim(strings.TrimSpace(parts[1]), "`")
	if _, err := os.Stat(filepath.Join(root, path)); err != nil {
		return nil, fmt.Errorf("no such file")
	}
	switch filepath.Ext(path) {
	case ".go":
		return []string{"go", "test", "-count=1", "-timeout", "120s", "-run", "^" + regexp.QuoteMeta(name) + "$", "./" + filepath.ToSlash(filepath.Dir(path))}, nil
	case ".py":
		return []string{"python3", "-m", "pytest", "-q", path + "::" + name}, nil
	case ".js", ".mjs", ".cjs", ".ts":
		return []string{"node", "--test", "--test-name-pattern", name, path}, nil
	}
	return nil, fmt.Errorf("no known runner for %s", filepath.Ext(path))
}

func replayFindings(path string, timeout time.Duration) (problems, unproven []string) {
	data, err := os.ReadFile(path)
	if err != nil {
		return []string{"read the plan: " + err.Error()}, nil
	}
	header, rows := plan.Table(string(data), "Findings")
	reproCol, statusCol := findingsColumn(header, "reproduction"), findingsColumn(header, "status")
	for _, row := range rows {
		if len(row) == 0 {
			continue
		}
		id := strings.Trim(strings.TrimSpace(row[0]), "`")
		command := ""
		if reproCol >= 0 && reproCol < len(row) {
			command = strings.TrimSpace(strings.Trim(strings.TrimSpace(row[reproCol]), "`"))
		}
		if command == "" || command == "-" || command == "—" {
			if statusCol >= 0 && statusCol < len(row) {
				switch strings.ToLower(strings.TrimSpace(row[statusCol])) {
				case "confirmed", "fixed", "gap-closed":
					unproven = append(unproven, fmt.Sprintf("finding %s has no reproduction, so its claim is unproven", id))
				}
			}
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		// nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command -- the command is the reproduction the plan row itself claims; it is read from the plan, never from a request
		cmd := exec.CommandContext(ctx, "sh", "-c", command)
		// A reproduction is written the way a row is: from the repository root, not from the plan's own
		// directory, which is where a relative command would not find what it names.
		cmd.Dir = witnessRoot(path)
		// The reproduction runs what a row claims, so its deadline ends the whole group it started: a descendant
		// holding the output open would otherwise outlive the check.
		processGroup(cmd)
		err := cmd.Run()
		timedOut := ctx.Err() != nil
		cancel()
		switch {
		case timedOut:
			problems = append(problems, fmt.Sprintf("finding %s reproduction timed out: %s", id, command))
		case err == nil:
			problems = append(problems, fmt.Sprintf("finding %s reproduction passes, so its claim is not demonstrated: %s", id, command))
		default:
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() == 127 {
				problems = append(problems, fmt.Sprintf("finding %s reproduction could not start %q: %v", id, command, err))
			}
		}
	}
	return
}

// causalitySnapshot is the part of a Findings row the causality rule judges: the first file it cites and its
// causality cell.
type causalitySnapshot struct {
	file      string
	causality string
}

// causalityProblems reads every row that claims its defect came with the change and refuses the one whose file the
// change does not touch: a defect on an untouched file was already there, and calling it introduced blocks a merge
// for something this change did not do (#402). Only rows the change against base added or edited are judged; a
// row already at the merge base whose cited file and causality match is left alone, and rows are matched by id.
func causalityProblems(planPath, base string) []string {
	data, err := os.ReadFile(planPath)
	if err != nil {
		return []string{"read the plan: " + err.Error()}
	}
	header, rows := plan.Table(string(data), "Findings")
	causalityCol, findCol := findingsColumn(header, "causality"), findingsColumn(header, "finding")
	if causalityCol < 0 || findCol < 0 {
		return nil
	}
	absPlan, err := filepath.Abs(planPath)
	if err != nil {
		return []string{fmt.Sprintf("--base %s: the change could not be read: %v", base, err)}
	}
	dir := filepath.Dir(absPlan)
	mergeBaseOut, err := exec.Command("git", "-C", dir, "merge-base", base, "HEAD").Output()
	if err != nil {
		return []string{fmt.Sprintf("--base %s: the change could not be read: %v", base, err)}
	}
	mergeBase := strings.TrimSpace(string(mergeBaseOut))
	if mergeBase == "" {
		return []string{fmt.Sprintf("--base %s: the change could not be read: no merge base with HEAD", base)}
	}
	out, err := exec.Command("git", "-C", dir, "diff", "--name-only", mergeBase+"...HEAD").Output()
	if err != nil {
		return []string{fmt.Sprintf("--base %s: the change could not be read: %v", base, err)}
	}
	touched := string(out)
	oldByID, err := causalityRowsAtBase(dir, absPlan, mergeBase)
	if err != nil {
		return []string{fmt.Sprintf("--base %s: the plan at %s could not be read: %v", base, mergeBase, err)}
	}
	var problems []string
	for _, r := range rows {
		if len(r) <= causalityCol || len(r) <= findCol {
			continue
		}
		if causalityCell(r[causalityCol]) != "introduced" {
			continue
		}
		id := strings.Trim(strings.TrimSpace(r[0]), "`")
		cites := citation.Extract(r[findCol])
		if len(cites) == 0 {
			continue
		}
		file := cites[0].Path
		oldRows := oldByID[strings.ToLower(id)]
		if len(oldRows) > 1 {
			problems = append(problems, fmt.Sprintf("finding %s repeats %d times in the plan at %s, so the change against %s cannot tell which row it matches", id, len(oldRows), mergeBase, base))
			continue
		}
		if len(oldRows) == 1 && oldRows[0].causality == "introduced" && oldRows[0].file != "" && citation.SamePath(oldRows[0].file, file) {
			continue
		}
		found := false
		for _, line := range strings.Split(touched, "\n") {
			if citation.SamePath(strings.TrimSpace(line), file) {
				found = true
				break
			}
		}
		if !found {
			problems = append(problems, fmt.Sprintf("finding %s says introduced, but %s is not touched by the change against %s: a defect on an untouched file was already there", id, file, base))
		}
	}
	return problems
}

func causalityCell(raw string) string {
	return strings.ToLower(strings.Trim(strings.TrimSpace(raw), "`"))
}

// causalityRowsAtBase reads the Findings rows the plan carried at mergeBase. A plan path absent at that commit
// is an empty map (every current row counts as added); a path outside the repository or an unreadable blob is
// handled by the caller, which fails closed on a real read error.
func causalityRowsAtBase(dir, absPlan, mergeBase string) (map[string][]causalitySnapshot, error) {
	rootOut, err := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return nil, err
	}
	root := strings.TrimSpace(string(rootOut))
	rel, err := filepath.Rel(root, absPlan)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return map[string][]causalitySnapshot{}, nil
	}
	relSlash := filepath.ToSlash(rel)
	blob, err := exec.Command("git", "-C", root, "cat-file", "blob", mergeBase+":"+relSlash).Output()
	if err != nil {
		treeOut, treeErr := exec.Command("git", "-C", root, "ls-tree", "--name-only", mergeBase, "--", relSlash).Output()
		if treeErr == nil && strings.TrimSpace(string(treeOut)) == "" {
			return map[string][]causalitySnapshot{}, nil
		}
		return nil, err
	}
	return parseCausalityRows(string(blob)), nil
}

func parseCausalityRows(doc string) map[string][]causalitySnapshot {
	header, rows := plan.Table(doc, "Findings")
	findCol, causalityCol := findingsColumn(header, "finding"), findingsColumn(header, "causality")
	out := map[string][]causalitySnapshot{}
	for _, r := range rows {
		if len(r) == 0 {
			continue
		}
		id := strings.ToLower(strings.Trim(strings.TrimSpace(r[0]), "`"))
		if id == "" {
			continue
		}
		snap := causalitySnapshot{}
		if findCol >= 0 && findCol < len(r) {
			if cites := citation.Extract(r[findCol]); len(cites) > 0 {
				snap.file = cites[0].Path
			}
		}
		if causalityCol >= 0 && causalityCol < len(r) {
			snap.causality = causalityCell(r[causalityCol])
		}
		out[id] = append(out[id], snap)
	}
	return out
}
