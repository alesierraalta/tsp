package findings

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/alesierraalta/tsp/internal/bench"
	"github.com/alesierraalta/tsp/internal/check"
	"github.com/alesierraalta/tsp/internal/gate"
)

// Coverage states returned by Coverage.
const (
	CoverageCovered        = "covered"
	CoverageNotCovered     = "not_covered"
	CoverageNothingToCover = "nothing_to_cover"
	CoverageUnknown        = "unknown"
)

// Exit codes for Coverage (4 is reserved by the CLI for JSON write failure).
const (
	ExitCovered        = 0
	ExitNotCovered     = 1
	ExitUnknown        = 2
	ExitNothingToCover = 3
)

// CoverageAnswer is what `tsp findings coverage` reports.
type CoverageAnswer struct {
	State          string   `json:"state"`
	Exit           int      `json:"exit"`
	Gate           string   `json:"gate"`
	GateReason     string   `json:"gate_reason"`
	Base           string   `json:"base,omitempty"`
	MergeBase      string   `json:"merge_base,omitempty"`
	Branch         string   `json:"branch,omitempty"`
	Round          int      `json:"round,omitempty"`
	UncoveredFiles []string `json:"uncovered_files"`
	Waiver         bool     `json:"waiver"`
	WaiverReason   string   `json:"waiver_reason,omitempty"`
	OptOut         bool     `json:"opt_out"`
	Reason         string   `json:"reason"`
	Message        string   `json:"message"`
}

// Text renders CoverageAnswer for human readers.
func (a CoverageAnswer) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %s\n", a.State, a.Reason)
	if a.Gate != "" || a.GateReason != "" {
		fmt.Fprintf(&b, "gate: %s (%s)\n", a.Gate, a.GateReason)
	}
	if len(a.UncoveredFiles) > 0 {
		fmt.Fprintf(&b, "uncovered: %s\n", strings.Join(a.UncoveredFiles, ", "))
	}
	if a.Waiver {
		fmt.Fprintf(&b, "waiver: %s\n", a.WaiverReason)
	}
	if a.OptOut {
		b.WriteString("opt-out: .no-testing-gate is present\n")
	}
	if a.Message != "" && a.Message != a.Reason {
		fmt.Fprintf(&b, "%s\n", a.Message)
	}
	return b.String()
}

// gitCov runs a read-only git command in dir with foreign repository env vars stripped.
func gitCov(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = bench.RepoFreeEnv(os.Environ())
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return string(out), nil
}

// resolveBase resolves explicitBase when given, or the repository's default base branch.
func resolveBase(top, explicit string) (string, error) {
	if explicit != "" {
		if strings.HasPrefix(explicit, "-") {
			return "", fmt.Errorf("base %q must not start with '-'", explicit)
		}
		if _, err := gitCov(top, "rev-parse", "--verify", "--quiet", explicit+"^{commit}"); err != nil {
			return "", fmt.Errorf("base %q does not resolve to a commit", explicit)
		}
		return explicit, nil
	}
	if sym, err := gitCov(top, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil {
		if ref := strings.TrimSpace(sym); ref != "" {
			if _, err := gitCov(top, "rev-parse", "--verify", "--quiet", ref+"^{commit}"); err == nil {
				return ref, nil
			}
		}
	}
	for _, ref := range []string{"origin/main", "origin/master", "main", "master"} {
		if _, err := gitCov(top, "rev-parse", "--verify", "--quiet", ref+"^{commit}"); err == nil {
			return ref, nil
		}
	}
	return "", errors.New("no base branch found (tried origin/HEAD, origin/main, origin/master, main, master); pass --base <ref>")
}

func mergeBaseOf(top, a, b string) (string, error) {
	out, err := gitCov(top, "merge-base", a, b)
	if err != nil {
		return "", err
	}
	mb := strings.TrimSpace(out)
	if mb == "" {
		return "", fmt.Errorf("no merge-base between %s and %s", a, b)
	}
	return mb, nil
}

func isAncestor(top, anc, desc string) bool {
	if anc == "" || desc == "" {
		return false
	}
	_, err := gitCov(top, "merge-base", "--is-ancestor", anc, desc)
	return err == nil
}

func digestFiles(files map[string]string) string {
	keys := make([]string, 0, len(files))
	for k := range files {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		fmt.Fprintf(h, "%s\x00%s\n", k, files[k])
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

func hashSection(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// normalizeFilePatch strips volatile git object ids and hunk line offsets so rebases,
// merges of the base branch, squashes and amends keep the same fingerprint for identical
// code changes, while preserving modes, deletions, renames (as delete+add), context lines,
// binary deltas and all added/removed lines.
func normalizeFilePatch(section string) string {
	section = strings.TrimSuffix(section, "\n")
	lines := strings.Split(section, "\n")
	out := make([]string, 0, len(lines))
	inBinary := false
	for _, line := range lines {
		if strings.HasPrefix(line, "GIT binary patch") {
			inBinary = true
			out = append(out, line)
			continue
		}
		if inBinary {
			out = append(out, line)
			continue
		}
		if strings.HasPrefix(line, "index ") {
			fields := strings.Fields(line)
			if len(fields) >= 3 {
				out = append(out, "index "+fields[2])
			} else {
				out = append(out, "index")
			}
			continue
		}
		if strings.HasPrefix(line, "@@ ") {
			if end := strings.Index(line[3:], " @@"); end >= 0 {
				out = append(out, "@@"+line[3+end+3:])
				continue
			}
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// prodDiff returns normalized per-file production diff fingerprints between from and to.
// When to is empty, from is diffed against the working tree and untracked production files
// are included as synthetic new-file entries.
func prodDiff(top, from, to string) (map[string]string, error) {
	nameArgs := []string{"-c", "core.quotepath=false", "diff", "--name-only", "-z", "--no-renames", from}
	if to != "" {
		nameArgs = append(nameArgs, to)
	}
	nameArgs = append(nameArgs, "--")
	out, err := gitCov(top, nameArgs...)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var paths []string
	for _, p := range strings.Split(out, "\x00") {
		if p != "" && gate.IsProductionSource(p) && !seen[p] {
			seen[p] = true
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)

	sections := map[string]*strings.Builder{}
	appendSection := func(path, raw string) {
		sb := sections[path]
		if sb == nil {
			sb = &strings.Builder{}
			sections[path] = sb
		} else {
			sb.WriteByte('\n')
		}
		sb.WriteString(normalizeFilePatch(raw))
	}

	headerToPath := make(map[string]string, len(paths))
	for _, p := range paths {
		headerToPath["diff --git a/"+p+" b/"+p] = p
	}

	const chunkSize = 200
	for start := 0; start < len(paths); start += chunkSize {
		end := start + chunkSize
		if end > len(paths) {
			end = len(paths)
		}
		chunk := paths[start:end]
		diffArgs := []string{
			"-c", "core.quotepath=false",
			"-c", "diff.algorithm=myers",
			"diff", "--no-color", "--no-ext-diff", "--no-textconv", "--no-renames",
			"--binary", "--src-prefix=a/", "--dst-prefix=b/", "-U3",
			from,
		}
		if to != "" {
			diffArgs = append(diffArgs, to)
		}
		diffArgs = append(diffArgs, "--")
		diffArgs = append(diffArgs, chunk...)
		raw, err := gitCov(top, diffArgs...)
		if err != nil {
			return nil, err
		}
		if raw != "" {
			for _, part := range splitDiffSections(raw) {
				firstLine, _, _ := strings.Cut(part, "\n")
				if p, ok := headerToPath[firstLine]; ok {
					appendSection(p, part)
				}
			}
		}
	}

	// Fallback for unusual paths (e.g. filenames containing newlines) whose header did not match.
	for _, p := range paths {
		if sections[p] != nil {
			continue
		}
		diffArgs := []string{
			"-c", "core.quotepath=false",
			"-c", "diff.algorithm=myers",
			"diff", "--no-color", "--no-ext-diff", "--no-textconv", "--no-renames",
			"--binary", "--src-prefix=a/", "--dst-prefix=b/", "-U3",
			from,
		}
		if to != "" {
			diffArgs = append(diffArgs, to)
		}
		diffArgs = append(diffArgs, "--", p)
		raw, err := gitCov(top, diffArgs...)
		if err != nil {
			return nil, err
		}
		if raw != "" {
			for _, part := range splitDiffSections(raw) {
				appendSection(p, part)
			}
		}
	}

	files := make(map[string]string, len(sections))
	for p, sb := range sections {
		files[p] = hashSection(sb.String())
	}

	// Include untracked production files when inspecting the working tree.
	if to == "" {
		untrackedOut, err := gitCov(top, "-c", "core.quotepath=false", "ls-files", "--others", "--exclude-standard", "-z")
		if err != nil {
			return nil, err
		}
		for _, p := range strings.Split(untrackedOut, "\x00") {
			if p == "" || !gate.IsProductionSource(p) {
				continue
			}
			h, err := hashUntrackedFile(top, p)
			if err != nil {
				return nil, err
			}
			files[p] = h
		}
	}

	return files, nil
}

func splitDiffSections(raw string) []string {
	if !strings.HasPrefix(raw, "diff --git ") {
		idx := strings.Index(raw, "\ndiff --git ")
		if idx < 0 {
			return nil
		}
		raw = raw[idx+1:]
	}
	parts := strings.Split(raw, "\ndiff --git ")
	out := make([]string, 0, len(parts))
	for i, part := range parts {
		if i > 0 {
			part = "diff --git " + part
		}
		out = append(out, part)
	}
	return out
}

func hashUntrackedFile(top, rel string) (string, error) {
	full := filepath.Join(top, rel)
	info, err := os.Lstat(full)
	if err != nil {
		return "", err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(full)
		if err != nil {
			return "", err
		}
		return hashSection("untracked symlink 120000 " + rel + "\n" + target), nil
	}
	if info.IsDir() {
		return hashSection("untracked dir " + rel), nil
	}
	body, err := os.ReadFile(full)
	if err != nil {
		return "", err
	}
	mode := "100644"
	if info.Mode()&0o111 != 0 {
		mode = "100755"
	}
	return hashSection("untracked file " + mode + " " + rel + "\n" + string(body)), nil
}

func captureBranchCoverage(top, commit, explicitBase string) (*CoverageRecord, error) {
	baseRef, err := resolveBase(top, explicitBase)
	if err != nil {
		return nil, err
	}
	mb, err := mergeBaseOf(top, baseRef, commit)
	if err != nil {
		return nil, err
	}
	files, err := prodDiff(top, mb, commit)
	if err != nil {
		return nil, err
	}
	return &CoverageRecord{
		BaseRef:   baseRef,
		MergeBase: mb,
		Digest:    digestFiles(files),
		Files:     files,
	}, nil
}

// recordCoverage attaches a CoverageRecord to a newly appended round. If advance did not append
// a round (same open round re-recorded without Pending), the existing round's Coverage is kept intact.
func recordCoverage(top, start, since string, prevCount int, explicitSince bool, l *Loop) {
	if l == nil || len(l.Rounds) <= prevCount {
		return
	}
	idx := len(l.Rounds) - 1
	cov, err := captureBranchCoverage(top, start, "")
	if err != nil {
		return
	}
	if idx == 0 {
		if explicitSince && !isAncestor(top, since, cov.MergeBase) {
			cov.Scoped = true
		}
		l.Rounds[idx].Coverage = cov
		return
	}
	// A later round opened by Pending only attacks the production files changed since the previous round's End.
	prev := l.Rounds[idx-1]
	if prev.Coverage == nil || prev.Coverage.Scoped || lapsed(top, prev.End) {
		cov.Scoped = true
		l.Rounds[idx].Coverage = cov
		return
	}
	touched, err := changedSource(top, prev.End, start)
	if err != nil {
		cov.Scoped = true
		l.Rounds[idx].Coverage = cov
		return
	}
	merged := make(map[string]string, len(prev.Coverage.Files)+len(touched))
	for k, v := range prev.Coverage.Files {
		merged[k] = v
	}
	for _, p := range touched {
		if h, ok := cov.Files[p]; ok {
			merged[p] = h
		} else {
			delete(merged, p)
		}
	}
	cov.Files = merged
	cov.Digest = digestFiles(merged)
	l.Rounds[idx].Coverage = cov
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func diffCoverageMaps(covered, current map[string]string) []string {
	seen := map[string]bool{}
	var uncovered []string
	for p, ch := range current {
		if oh, ok := covered[p]; !ok || oh != ch {
			seen[p] = true
			uncovered = append(uncovered, p)
		}
	}
	for p := range covered {
		if _, ok := current[p]; !ok && !seen[p] {
			uncovered = append(uncovered, p)
		}
	}
	sort.Strings(uncovered)
	return uncovered
}

func oldRoundCoverage(top, baseRef string, l *Loop) (*CoverageRecord, string) {
	last := l.Rounds[len(l.Rounds)-1]
	if last.End == "" || lapsed(top, last.End) {
		return nil, fmt.Sprintf("the last recorded round has no stored coverage fingerprint and its commit %s is no longer in the repository", last.End)
	}
	mb, err := mergeBaseOf(top, baseRef, last.End)
	if err != nil {
		return nil, fmt.Sprintf("the last recorded round has no stored coverage fingerprint and no merge-base with %s could be found", baseRef)
	}
	first := l.Rounds[0]
	if first.Base == "" || lapsed(top, first.Base) || !isAncestor(top, first.Base, mb) {
		return nil, "the last recorded round has no stored coverage fingerprint and its base does not reach the branch base"
	}
	if len(l.Rounds) > 1 {
		if _, live := alive(top, l); !live {
			return nil, "the last recorded round has no stored coverage fingerprint and an earlier round's commit is gone"
		}
	}
	files, err := prodDiff(top, mb, last.End)
	if err != nil {
		return nil, "could not read the production diff of the last recorded round: " + err.Error()
	}
	return &CoverageRecord{
		BaseRef:   baseRef,
		MergeBase: mb,
		Digest:    digestFiles(files),
		Files:     files,
	}, ""
}

func recordCommand(dir string) string {
	return "tsp findings record --cwd " + dir
}

func coverageCommand(dir string) string {
	return "tsp findings coverage --cwd " + dir + " --base <ref>"
}

// Coverage answers whether a recorded TSP round covers the current branch's production diff
// against its base branch. It is strictly read-only: it never creates, locks or modifies the registry.
func Coverage(dir, explicitBase string) (CoverageAnswer, int) {
	ans := CoverageAnswer{
		State:          CoverageUnknown,
		Exit:           ExitUnknown,
		UncoveredFiles: []string{},
	}
	setUnknown := func(reason, msg string) (CoverageAnswer, int) {
		ans.State = CoverageUnknown
		ans.Exit = ExitUnknown
		ans.Reason = reason
		ans.Message = msg
		return ans, ExitUnknown
	}

	top, err := gitCov(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return setUnknown("not a git repository", "run this command inside a git repository")
	}
	top = strings.TrimSpace(top)

	// Read gate level and .no-testing-gate using internal/check's single source of truth.
	gs, gateErr := check.ResolveGate(top, check.Deps{})
	ans.Gate = gs.Decision.Level
	ans.GateReason = gs.Decision.Reason
	ans.OptOut = gs.OptOut
	if gateErr != nil {
		if ans.GateReason == "" {
			ans.GateReason = gateErr.Error()
		}
		return setUnknown(gateErr.Error(), gateErr.Error())
	}

	// Load registry read-only before answering anything about coverage or nothing_to_cover:
	// a detached HEAD or unreadable registry must always answer unknown, never covered.
	r, _, _, loadErr := load(top)
	if loadErr != nil {
		if NoRecord(loadErr) {
			return setUnknown(loadErr.Error(), "switch to a branch, run TSP, then run `"+recordCommand(dir)+"`")
		}
		return setUnknown(loadErr.Error(), "inspect or repair the findings registry; coverage cannot be confirmed while it is unreadable")
	}
	ans.Branch = r.Branch

	baseRef, err := resolveBase(top, strings.TrimSpace(explicitBase))
	if err != nil {
		return setUnknown(err.Error(), "pass the base branch: `"+coverageCommand(dir)+"`")
	}
	ans.Base = baseRef

	mb, err := mergeBaseOf(top, baseRef, "HEAD")
	if err != nil {
		return setUnknown(err.Error(), "no common ancestor with "+baseRef+": pass the right base with `"+coverageCommand(dir)+"`")
	}
	ans.MergeBase = mb

	current, err := prodDiff(top, mb, "")
	if err != nil {
		return setUnknown("could not read the branch production diff: "+err.Error(), "fix the git error and run `tsp findings coverage --cwd "+dir+"` again")
	}
	currentFiles := sortedKeys(current)

	if len(currentFiles) > 0 {
		if reason, ok := check.Waived(top, currentFiles, check.Deps{}); ok {
			ans.Waiver = true
			ans.WaiverReason = reason
		}
	}

	if len(currentFiles) == 0 {
		ans.State = CoverageNothingToCover
		ans.Exit = ExitNothingToCover
		ans.Reason = "no production source changed against " + baseRef
		ans.Message = "nothing to cover: no production source changed against " + baseRef
		return ans, ExitNothingToCover
	}

	if r.Loop == nil || len(r.Loop.Rounds) == 0 {
		ans.State = CoverageNotCovered
		ans.Exit = ExitNotCovered
		ans.UncoveredFiles = currentFiles
		ans.Reason = "no TSP round is recorded for branch " + r.Branch
		ans.Message = coverageDebtMessage(ans, dir, currentFiles)
		return ans, ExitNotCovered
	}

	last := r.Loop.Rounds[len(r.Loop.Rounds)-1]
	ans.Round = last.N

	cov := last.Coverage
	if cov == nil {
		var reason string
		cov, reason = oldRoundCoverage(top, baseRef, r.Loop)
		if cov == nil {
			return setUnknown(reason, reason+"; run TSP and then `"+recordCommand(dir)+"`")
		}
	}
	if cov.Scoped {
		reason := fmt.Sprintf("round %d only covered a partial scope, so full branch coverage cannot be confirmed", last.N)
		return setUnknown(reason, reason+"; run TSP on the full branch and then `"+recordCommand(dir)+"`")
	}

	uncovered := diffCoverageMaps(cov.Files, current)
	if len(uncovered) == 0 {
		ans.State = CoverageCovered
		ans.Exit = ExitCovered
		ans.Reason = fmt.Sprintf("round %d covers the current production diff against %s", last.N, baseRef)
		ans.Message = fmt.Sprintf("covered by round %d", last.N)
		return ans, ExitCovered
	}

	ans.State = CoverageNotCovered
	ans.Exit = ExitNotCovered
	ans.UncoveredFiles = uncovered
	ans.Reason = fmt.Sprintf("production files changed since round %d: %s", last.N, strings.Join(uncovered, ", "))
	ans.Message = coverageDebtMessage(ans, dir, uncovered)
	return ans, ExitNotCovered
}

func coverageDebtMessage(ans CoverageAnswer, dir string, files []string) string {
	suffix := ""
	if ans.Waiver {
		suffix = " (waived via " + check.WaiverName + ": " + ans.WaiverReason + ")"
	} else if ans.OptOut {
		suffix = " (.no-testing-gate is present)"
	}
	return fmt.Sprintf("uncovered production files (%s): run TSP, commit the changes, then run `%s`%s", strings.Join(files, ", "), recordCommand(dir), suffix)
}
