package findings

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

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

// CoverageAnswer is what `tsp findings coverage` reports for the committed code at HEAD.
type CoverageAnswer struct {
	State            string   `json:"state"`
	Exit             int      `json:"exit"`
	Gate             string   `json:"gate"`
	GateReason       string   `json:"gate_reason"`
	Base             string   `json:"base,omitempty"`
	MergeBase        string   `json:"merge_base,omitempty"`
	Branch           string   `json:"branch,omitempty"`
	Round            int      `json:"round,omitempty"`
	UncoveredFiles   []string `json:"uncovered_files"`
	UncommittedFiles []string `json:"uncommitted_files"`
	Submodules       []string `json:"submodules,omitempty"`
	Waiver           bool     `json:"waiver"`
	WaiverReason     string   `json:"waiver_reason,omitempty"`
	OptOut           bool     `json:"opt_out"`
	Reason           string   `json:"reason"`
	Message          string   `json:"message"`
	comparedWith     string
}

func (a *CoverageAnswer) asUnknown(reason, msg string) (CoverageAnswer, int) {
	a.State, a.Exit, a.Reason, a.Message = CoverageUnknown, ExitUnknown, reason, msg
	return *a, ExitUnknown
}

// Text renders CoverageAnswer for human readers, quoting file names.
func (a CoverageAnswer) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %s\n", a.State, a.Reason)
	if a.Gate != "" || a.GateReason != "" {
		fmt.Fprintf(&b, "gate: %s (%s)\n", a.Gate, a.GateReason)
	}
	if len(a.UncoveredFiles) > 0 {
		fmt.Fprintf(&b, "uncovered: %s\n", quotePaths(a.UncoveredFiles))
	}
	if len(a.UncommittedFiles) > 0 {
		fmt.Fprintf(&b, "uncommitted: %s\n", quotePaths(a.UncommittedFiles))
	}
	for _, sub := range a.Submodules {
		fmt.Fprintf(&b, "submodule %s changed and is not covered in this repository: TSP must run inside it\n", sub)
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
	// Read just before a push, "covered" passes for a general approval, and errors of other checks went unsaid.
	if a.State == CoverageCovered {
		b.WriteString("This is about tests only. If a type check, linter or build you ran reported errors, tell the user, even if you think they are false.\n")
	}
	return b.String()
}

func quotePaths(paths []string) string {
	out := make([]string, len(paths))
	for i, p := range paths {
		out[i] = strconv.Quote(p)
	}
	return strings.Join(out, ", ")
}

func gitCov(dir string, args ...string) (string, error) {
	return gitCovCtx(context.Background(), dir, args...)
}

func gitCovCtx(ctx context.Context, dir string, args ...string) (string, error) {
	env := envWithoutGitWrapper(bench.RepoFreeEnv(os.Environ()))
	cmd := exec.CommandContext(ctx, realGitBin(envPath(env)), append([]string{"-C", dir}, args...)...)
	cmd.WaitDelay = 500 * time.Millisecond
	cmd.Env = env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return string(out), nil
}

type covGitFunc func(dir string, args ...string) (string, error)

func resolveBaseWith(top, explicit string, runGit covGitFunc) (string, error) {
	if explicit != "" {
		if strings.HasPrefix(explicit, "-") {
			return "", fmt.Errorf("base %q must not start with '-'", explicit)
		}
		if _, err := runGit(top, "rev-parse", "--verify", "--quiet", explicit+"^{commit}"); err != nil {
			return "", fmt.Errorf("base %q does not resolve to a commit", explicit)
		}
		return explicit, nil
	}
	if sym, err := runGit(top, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD"); err == nil {
		if ref := strings.TrimSpace(sym); ref != "" {
			if _, err := runGit(top, "rev-parse", "--verify", "--quiet", ref+"^{commit}"); err == nil {
				return ref, nil
			}
		}
	}
	for _, ref := range []string{"origin/main", "origin/master", "main", "master"} {
		if _, err := runGit(top, "rev-parse", "--verify", "--quiet", ref+"^{commit}"); err == nil {
			return ref, nil
		}
	}
	return "", errors.New("no base branch found (tried origin/HEAD, origin/main, origin/master, main, master); pass --base <ref>")
}

func mergeBaseOfWith(top, a, b string, runGit covGitFunc) (string, error) {
	out, err := runGit(top, "merge-base", a, b)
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

// diffTree reads production path mode/oid pairs between two commits via git plumbing, and reports
// changed gitlinks separately: they are not production source in the parent.
func diffTreeRawWith(top string, runGit covGitFunc, args ...string) (map[string]CoverageEntry, []string, error) {
	out, err := runGit(top, append([]string{"diff-tree"}, args...)...)
	if err != nil {
		return nil, nil, err
	}
	return parseDiffTreeRaw(out)
}

func diffTreeDetailedWith(top, from, to string, runGit covGitFunc) (map[string]CoverageEntry, []string, error) {
	return diffTreeRawWith(top, runGit, "-r", "--no-renames", "--raw", "-z", from, to)
}

func parseDiffTreeRaw(out string) (map[string]CoverageEntry, []string, error) {
	entries := map[string]CoverageEntry{}
	subSet := map[string]bool{}
	fields := strings.Split(out, "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		if err := parseDiffTreeRecord(fields[i], fields[i+1], entries, subSet); err != nil {
			return nil, nil, err
		}
	}
	return entries, sortedEntryKeys(subSet), nil
}

func parseDiffTreeRecord(meta, path string, entries map[string]CoverageEntry, subSet map[string]bool) error {
	if path == "" || !strings.HasPrefix(meta, ":") {
		return nil
	}
	parts := strings.Fields(meta[1:])
	if len(parts) < 5 {
		return fmt.Errorf("unexpected diff-tree record for %q", path)
	}
	if parts[0] == gate.GitlinkMode || parts[1] == gate.GitlinkMode {
		subSet[path] = true
		return nil
	}
	if !gate.IsProductionSource(path) {
		return nil
	}
	e := CoverageEntry{BaseMode: parts[0], HeadMode: parts[1], BaseOID: parts[2], HeadOID: parts[3]}
	if e.BaseMode == "000000" {
		e.BaseMode, e.BaseOID = "", ""
	}
	if e.HeadMode == "000000" {
		e.HeadMode, e.HeadOID = "", ""
	}
	entries[path] = e
	return nil
}

func diffTreeWith(top, from, to string, runGit covGitFunc) (map[string]CoverageEntry, error) {
	entries, _, err := diffTreeDetailedWith(top, from, to, runGit)
	return entries, err
}

func diffTree(top, from, to string) (map[string]CoverageEntry, error) {
	return diffTreeWith(top, from, to, gitCov)
}

type treeEntry struct {
	mode string
	oid  string
}

type treeCache map[string]map[string]treeEntry

// lsTreeAllWith reads every entry in ref's tree in a single git call, so checking hundreds of changed
// paths never spawns one git process per file (#961). -t lists directories too: a path that is a
// directory in ref must not read as absent, or it would match a deleted file (#978).
func lsTreeAllWith(top, ref string, runGit covGitFunc) (map[string]treeEntry, error) {
	out, err := runGit(top, "ls-tree", "-r", "-t", "-z", ref)
	if err != nil {
		return nil, err
	}
	entries := map[string]treeEntry{}
	for raw := range strings.SplitSeq(out, "\x00") {
		if raw == "" {
			continue
		}
		header, path, ok := strings.Cut(raw, "\t")
		if !ok {
			return nil, fmt.Errorf("unexpected ls-tree output for %q", ref)
		}
		parts := strings.Fields(header)
		if len(parts) < 3 {
			return nil, fmt.Errorf("unexpected ls-tree header for %q", path)
		}
		entries[path] = treeEntry{mode: parts[0], oid: parts[2]}
	}
	return entries, nil
}

func (c treeCache) lookup(top, ref, path string, runGit covGitFunc) (mode, oid string, err error) {
	tree, ok := c[ref]
	if !ok {
		tree, err = lsTreeAllWith(top, ref, runGit)
		if err != nil {
			return "", "", err
		}
		c[ref] = tree
	}
	entry := tree[path]
	return entry.mode, entry.oid, nil
}

func isRegularMode(mode string) bool { return mode == "100644" || mode == "100755" }

func mergedMode(recBase, recHead, curBase string) (string, bool) {
	switch {
	case curBase == recBase:
		return recHead, true
	case recHead == recBase:
		return curBase, true
	case recHead == curBase:
		return recHead, true
	}
	return "", false
}

// threeWayMatchesHeadCtx checks whether a clean textual three-way merge of recorded base,
// recorded head and current base reproduces the current HEAD blob byte-for-byte with matching mode.
func threeWayMatchesHeadCtx(ctx context.Context, top string, rec CoverageEntry, curBaseMode, curBaseOID, curHeadMode, curHeadOID string, runGit covGitFunc) bool {
	if curBaseMode == rec.BaseMode && curBaseOID == rec.BaseOID {
		return false
	}
	if !isRegularMode(rec.BaseMode) || !isRegularMode(rec.HeadMode) || !isRegularMode(curBaseMode) || !isRegularMode(curHeadMode) {
		return false
	}
	wantMode, ok := mergedMode(rec.BaseMode, rec.HeadMode, curBaseMode)
	if !ok || curHeadMode != wantMode {
		return false
	}
	recBase, err := runGit(top, "cat-file", "blob", rec.BaseOID)
	if err != nil {
		return false
	}
	recHead, err := runGit(top, "cat-file", "blob", rec.HeadOID)
	if err != nil {
		return false
	}
	curBase, err := runGit(top, "cat-file", "blob", curBaseOID)
	if err != nil {
		return false
	}
	curHead, err := runGit(top, "cat-file", "blob", curHeadOID)
	if err != nil {
		return false
	}
	for _, b := range []string{recBase, recHead, curBase, curHead} {
		if strings.IndexByte(b, 0) >= 0 {
			return false
		}
	}
	tmp, err := os.MkdirTemp("", "tsp-merge-*")
	if err != nil {
		return false
	}
	defer os.RemoveAll(tmp)
	pHead := filepath.Join(tmp, "head")
	pBase := filepath.Join(tmp, "base")
	pOther := filepath.Join(tmp, "other")
	if os.WriteFile(pHead, []byte(recHead), 0o600) != nil || os.WriteFile(pBase, []byte(recBase), 0o600) != nil || os.WriteFile(pOther, []byte(curBase), 0o600) != nil {
		return false
	}
	env := envWithoutGitWrapper(bench.RepoFreeEnv(os.Environ()))
	cmd := exec.CommandContext(ctx, realGitBin(envPath(env)), "merge-file", "-p", pHead, pBase, pOther)
	cmd.WaitDelay = 500 * time.Millisecond
	cmd.Env = env
	var merged bytes.Buffer
	cmd.Stdout = &merged
	if err := cmd.Run(); err != nil {
		return false
	}
	return merged.String() == curHead
}

func uncommittedWith(top string, runGit covGitFunc) ([]string, []string, error) {
	out, err := runGit(top, "-c", "core.quotepath=false", "status", "--porcelain=v2", "-z", "--untracked-files=all", "--no-renames")
	if err != nil {
		return []string{}, []string{}, fmt.Errorf("could not read uncommitted changes: %w", err)
	}
	if out == "" {
		return []string{}, []string{}, nil
	}
	changes := gate.ParsePorcelainChanges(out)
	subSet := map[string]bool{}
	for _, p := range changes.Submodules {
		if p != "" {
			subSet[p] = true
		}
	}
	seen := map[string]bool{}
	for _, p := range changes.Paths {
		if p != "" && gate.IsProductionSource(p) && !subSet[p] {
			seen[p] = true
		}
	}
	return sortedEntryKeys(seen), sortedEntryKeys(subSet), nil
}

func captureBranchCoverage(top, branch, commit, explicitBase string) (*CoverageRecord, error) {
	ctx := context.Background()
	if explicitBase == "" {
		if rec, ok := remoteHeldCoverageForCommitWith(ctx, top, branch, commit, gitCov); ok {
			return rec, nil
		}
	}
	baseRef, err := resolveBaseWith(top, explicitBase, gitCov)
	if err != nil {
		return nil, err
	}
	mb, err := mergeBaseOfWith(top, baseRef, commit, gitCov)
	if err != nil {
		return nil, err
	}
	entries, err := diffTreeWith(top, mb, commit, gitCov)
	if err != nil {
		return nil, err
	}
	return &CoverageRecord{BaseRef: baseRef, MergeBase: mb, Entries: entries}, nil
}

// recordCoverage stores the branch's plumbing entries for a newly appended round, or updates
// the open round's coverage when re-recorded at a new commit (covering only what record judged).
func recordCoverage(top, branch, start, since string, prevCount int, explicitSince bool, l *Loop) {
	if l == nil || len(l.Rounds) == 0 {
		return
	}
	idx := len(l.Rounds) - 1
	cov, err := captureBranchCoverage(top, branch, start, "")
	if err != nil {
		return
	}
	// Re-recording on an open round without Pending ran RedCheckAt(top, suite, last.Base).
	if len(l.Rounds) <= prevCount {
		last := &l.Rounds[idx]
		if last.Coverage != nil && last.Coverage.Scoped {
			return
		}
		if last.Base != "" && !lapsed(top, last.Base) && isAncestor(top, last.Base, cov.MergeBase) {
			last.Coverage = cov
			return
		}
		if last.Coverage != nil && last.Base != "" && !lapsed(top, last.Base) {
			if !extendCoverage(top, last.Base, start, cov, last.Coverage) {
				cov.Scoped = true
				last.Coverage = cov
			}
			return
		}
		cov.Scoped = true
		last.Coverage = cov
		return
	}
	if idx == 0 {
		if explicitSince && !isAncestor(top, since, cov.MergeBase) {
			cov.Scoped = true
		}
		l.Rounds[idx].Coverage = cov
		return
	}
	// A later round opened by Pending only attacks the production files changed between prev.End
	// and the round's own End (the pinned Pending commit), never files committed afterwards.
	prev := l.Rounds[idx-1]
	if prev.Coverage == nil || prev.Coverage.Scoped || lapsed(top, prev.End) {
		cov.Scoped = true
		l.Rounds[idx].Coverage = cov
		return
	}
	roundEnd := l.Rounds[idx].End
	if roundEnd == "" {
		roundEnd = start
	}
	roundCov := cov
	if roundEnd != start {
		roundCov, err = captureBranchCoverage(top, branch, roundEnd, "")
		if err != nil {
			cov.Scoped = true
			l.Rounds[idx].Coverage = cov
			return
		}
	}
	merged := cloneCoverage(prev.Coverage)
	if !extendCoverage(top, prev.End, roundEnd, roundCov, merged) {
		cov.Scoped = true
		l.Rounds[idx].Coverage = cov
		return
	}
	l.Rounds[idx].Coverage = merged
}

func cloneCoverage(src *CoverageRecord) *CoverageRecord {
	dst := &CoverageRecord{BaseRef: src.BaseRef, MergeBase: src.MergeBase, Scoped: src.Scoped, Entries: make(map[string]CoverageEntry, len(src.Entries))}
	for k, v := range src.Entries {
		dst.Entries[k] = v
	}
	return dst
}

func extendCoverage(top, from, to string, latest, target *CoverageRecord) bool {
	touched, err := diffTree(top, from, to)
	if err != nil {
		return false
	}
	if target.Entries == nil {
		target.Entries = map[string]CoverageEntry{}
	}
	for path := range touched {
		if e, ok := latest.Entries[path]; ok {
			target.Entries[path] = e
		} else {
			delete(target.Entries, path)
		}
	}
	target.BaseRef, target.MergeBase = latest.BaseRef, latest.MergeBase
	return true
}

func sortedEntryKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func uncoveredPathsForRefCtx(ctx context.Context, top, commitRef string, rec *CoverageRecord, curDiff map[string]CoverageEntry, runGit covGitFunc) ([]string, error) {
	union := make(map[string]struct{}, len(rec.Entries)+len(curDiff))
	for p := range rec.Entries {
		union[p] = struct{}{}
	}
	for p := range curDiff {
		union[p] = struct{}{}
	}
	trees := treeCache{}
	var uncovered []string
	for _, p := range sortedEntryKeys(union) {
		recEntry, inRec := rec.Entries[p]
		curEntry, inCur := curDiff[p]
		if !inRec {
			uncovered = append(uncovered, p)
			continue
		}
		if !inCur {
			mode, oid, err := trees.lookup(top, commitRef, p, runGit)
			if err != nil {
				return nil, err
			}
			curEntry = CoverageEntry{BaseMode: mode, BaseOID: oid, HeadMode: mode, HeadOID: oid}
		}
		if curEntry.HeadMode == recEntry.HeadMode && curEntry.HeadOID == recEntry.HeadOID {
			continue
		}
		if threeWayMatchesHeadCtx(ctx, top, recEntry, curEntry.BaseMode, curEntry.BaseOID, curEntry.HeadMode, curEntry.HeadOID, runGit) {
			continue
		}
		uncovered = append(uncovered, p)
	}
	return uncovered, nil
}

func recordCommand(dir string) string { return "tsp findings record --cwd " + shellQuote(dir) }

func coverageCommand(dir string) string {
	return "tsp findings coverage --cwd " + shellQuote(dir) + " --base <ref>"
}

// commitWaiverReaderWith reads .tsp-waiver.json from the working tree when judging HEAD (so an
// uncommitted waiver just written by `tsp check --no-test-needed` is still reported) or from the
// target commit blob when judging a non-HEAD commit, while reading production files from the
// committed blobs.
func commitWaiverReaderWith(top, commitRef string, isHead bool, curDiff map[string]CoverageEntry, runGit covGitFunc) func(string) (string, error) {
	return func(p string) (string, error) {
		rel, err := filepath.Rel(top, p)
		if err != nil {
			return "", err
		}
		rel = filepath.ToSlash(rel)
		if rel == check.WaiverName {
			if isHead {
				b, err := os.ReadFile(p)
				return string(b), err
			}
			out, err := runGit(top, "show", commitRef+":"+check.WaiverName)
			if err != nil {
				return "", os.ErrNotExist
			}
			return out, nil
		}
		entry, ok := curDiff[rel]
		if !ok || entry.HeadOID == "" {
			return "", os.ErrNotExist
		}
		return runGit(top, "cat-file", "blob", entry.HeadOID)
	}
}

// Coverage answers whether the last recorded TSP round covers the committed production diff at HEAD
// against the base branch. It is strictly read-only: it never creates, locks or modifies the registry.
func Coverage(dir, explicitBase string) (CoverageAnswer, int) {
	return coverageWithGit(dir, explicitBase, gitCov)
}

func coverageWithGit(dir, explicitBase string, runGit covGitFunc) (CoverageAnswer, int) {
	return coverageForRefCtx(context.Background(), dir, "", "HEAD", explicitBase, runGit)
}

func coverageForRefCtx(ctx context.Context, dir, branch, commitRef, explicitBase string, runGit covGitFunc) (CoverageAnswer, int) {
	return coverageForRefOptsCtx(ctx, dir, branch, commitRef, explicitBase, nil, runGit)
}

func coverageTopWith(dir string, isHead bool, ans *CoverageAnswer, runGit covGitFunc) (string, CoverageAnswer, int) {
	top, err := runGit(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		failAns, code := ans.asUnknown("not a git repository", "run this command inside a git repository")
		return "", failAns, code
	}
	top = strings.TrimSpace(top)
	if isHead {
		files, uncommittedSubs, err := uncommittedWith(top, runGit)
		if err != nil {
			failAns, code := ans.asUnknown(err.Error(), "fix the git error and run `"+coverageCommand(dir)+"` again")
			return "", failAns, code
		}
		ans.UncommittedFiles = files
		ans.Submodules = append(ans.Submodules, uncommittedSubs...)
	}
	return top, CoverageAnswer{}, 0
}

func coverageGateWith(top string, ans *CoverageAnswer) (CoverageAnswer, int) {
	gs, gateErr := check.ResolveGate(top, check.Deps{})
	ans.Gate, ans.GateReason, ans.OptOut = gs.Decision.Level, gs.Decision.Reason, gs.OptOut
	if gateErr != nil {
		if ans.GateReason == "" {
			ans.GateReason = gateErr.Error()
		}
		return ans.asUnknown(gateErr.Error(), gateErr.Error())
	}
	return CoverageAnswer{}, 0
}

func coverageRegistryWith(top, dir, branch string, ans *CoverageAnswer, runGit covGitFunc) (*registry, CoverageAnswer, int) {
	r, _, _, loadErr := loadForBranchWithGit(top, branch, func(d string, args ...string) (string, error) {
		out, err := runGit(d, args...)
		return strings.TrimSpace(out), err
	})
	if loadErr != nil {
		if NoRecord(loadErr) {
			failAns, code := ans.asUnknown(loadErr.Error(), "switch to a branch, run TSP, then run `"+recordCommand(dir)+"`")
			return nil, failAns, code
		}
		failAns, code := ans.asUnknown(loadErr.Error(), "inspect or repair the findings registry; coverage cannot be confirmed while it is unreadable")
		return nil, failAns, code
	}
	return r, CoverageAnswer{}, 0
}

func mergeCoverageSubmodulesWith(ans *CoverageAnswer, committedSubs []string) {
	if len(committedSubs) == 0 {
		return
	}
	subSet := map[string]bool{}
	for _, sub := range append(ans.Submodules, committedSubs...) {
		if sub != "" {
			subSet[sub] = true
		}
	}
	ans.Submodules = sortedEntryKeys(subSet)
}

func checkCoverageWaiverWith(top, commitRef string, isHead bool, ans *CoverageAnswer, plan coverageDiffPlan, runGit covGitFunc) {
	waiverFiles := sortedEntryKeys(plan.waiverDiff)
	if reason, ok := check.Waived(top, waiverFiles, check.Deps{ReadFile: commitWaiverReaderWith(top, commitRef, isHead, plan.waiverDiff, runGit)}); ok {
		ans.Waiver, ans.WaiverReason = true, reason
	}
}

func nothingToCoverAnswer(ans *CoverageAnswer, plan coverageDiffPlan) (CoverageAnswer, int) {
	ans.State, ans.Exit = CoverageNothingToCover, ExitNothingToCover
	if plan.remoteHeld {
		ans.Reason = "no production source is published that " + plan.remote + " does not already hold"
		ans.Message = ans.Reason
	} else {
		ans.Reason = "no production source changed against " + plan.baseRef
		ans.Message = "nothing to cover: no production source changed against " + plan.baseRef
	}
	return *ans, ExitNothingToCover
}

func coverageWithoutRecordedRoundWith(top, commitRef, dir, branch string, ans *CoverageAnswer, curDiff map[string]CoverageEntry, curFiles []string, runGit covGitFunc) (CoverageAnswer, int) {
	uncovered := filterCrossBranchCovered(top, branch, commitRef, curDiff, curFiles, runGit)
	if len(uncovered) == 0 {
		ans.State, ans.Exit = CoverageCovered, ExitCovered
		ans.Reason = "recorded coverage under another local branch matches every pushed production file"
		ans.Message = "covered by recorded coverage on another branch"
		return *ans, ExitCovered
	}
	ans.State, ans.Exit, ans.UncoveredFiles = CoverageNotCovered, ExitNotCovered, uncovered
	ans.Reason = "no TSP round is recorded for branch " + branch
	ans.Message = coverageDebtMessage(*ans, dir, 0, uncovered)
	return *ans, ExitNotCovered
}

func validateLastCoverageRoundWith(last Round, dir string, ans *CoverageAnswer) (CoverageAnswer, int, bool) {
	if last.Coverage == nil {
		reason := "the last recorded round has no stored coverage entries"
		failAns, code := ans.asUnknown(reason, reason+"; run TSP and then `"+recordCommand(dir)+"`")
		return failAns, code, true
	}
	if last.Coverage.Scoped {
		reason := fmt.Sprintf("round %d only covered a partial scope, so full branch coverage cannot be confirmed", last.N)
		failAns, code := ans.asUnknown(reason, reason+"; run TSP on the full branch and then `"+recordCommand(dir)+"`")
		return failAns, code, true
	}
	if last.RanNoTest {
		reason := fmt.Sprintf("round %d ran no test: %s matched none", last.N, quotedSuites(last.Suites))
		failAns, code := ans.asUnknown(reason, reason+"; name a suite that runs the tests of this change with `"+recordCommand(dir)+" --suite \"<command>\"`")
		return failAns, code, true
	}
	return CoverageAnswer{}, 0, false
}

func quotedSuites(suites []string) string { return "`" + strings.Join(suites, "`, `") + "`" }

func uncoveredForRoundWith(ctx context.Context, top, commitRef string, last Round, plan coverageDiffPlan, runGit covGitFunc) ([]string, error) {
	if plan.remoteHeld {
		return uncoveredPathsForNeededCtx(ctx, top, commitRef, last.Coverage, plan.curDiff, runGit)
	}
	return uncoveredPathsForRefCtx(ctx, top, commitRef, last.Coverage, plan.curDiff, runGit)
}

// unwitnessed says that no test backs a covered answer, which otherwise reads as one that does (#864).
func unwitnessed(rounds []Round) string {
	var ignored []string
	for _, round := range rounds {
		if round.Witnessed || len(round.New) > 0 {
			return ""
		}
		ignored = append(ignored, round.LeftIgnored...)
	}
	note := "; no witness backs it: no test recorded in this loop fails without the change"
	if len(ignored) > 0 {
		slices.Sort(ignored)
		note += "; ignored by git, so never a witness: " + quotePaths(slices.Compact(ignored))
	}
	return note
}

func coveredRoundAnswer(ans *CoverageAnswer, loop *Loop, baseRef string) (CoverageAnswer, int) {
	last := loop.Rounds[len(loop.Rounds)-1]
	ans.State, ans.Exit = CoverageCovered, ExitCovered
	ans.Reason = fmt.Sprintf("round %d covers the current production diff against %s", last.N, baseRef) + unwitnessed(loop.Rounds)
	ans.Message = fmt.Sprintf("covered by round %d", last.N)
	return *ans, ExitCovered
}

func notCoveredRoundAnswer(last Round, dir string, ans *CoverageAnswer, uncovered []string) (CoverageAnswer, int) {
	ans.State, ans.Exit, ans.UncoveredFiles = CoverageNotCovered, ExitNotCovered, uncovered
	ans.Reason = fmt.Sprintf("production files changed since round %d: %s", last.N, quotePaths(uncovered))
	ans.Message = coverageDebtMessage(*ans, dir, last.N, uncovered)
	return *ans, ExitNotCovered
}

func coverageForRefOptsCtx(ctx context.Context, dir, branch, commitRef, explicitBase string, opts *coverageOptions, runGit covGitFunc) (CoverageAnswer, int) {
	isHead := branch == "" && (commitRef == "" || commitRef == "HEAD")
	if commitRef == "" {
		commitRef = "HEAD"
	}
	ans := CoverageAnswer{
		State:            CoverageUnknown,
		Exit:             ExitUnknown,
		UncoveredFiles:   []string{},
		UncommittedFiles: []string{},
	}
	top, failAns, failCode := coverageTopWith(dir, isHead, &ans, runGit)
	if failCode != 0 {
		return failAns, failCode
	}
	if nextAns, code := coverageGateWith(top, &ans); code != 0 {
		return nextAns, code
	}
	r, nextAns, code := coverageRegistryWith(top, dir, branch, &ans, runGit)
	if code != 0 {
		return nextAns, code
	}
	ans.Branch = r.Branch
	planOpts := opts
	if planOpts == nil && strings.TrimSpace(explicitBase) == "" {
		if o, ok := remoteHeldCoverageOptionsWith(top, r.Branch, "origin", runGit); ok {
			planOpts = o
		}
	}
	plan, failAns, failCode := planCoverageDiffWith(ctx, top, commitRef, dir, explicitBase, planOpts, &ans, runGit)
	if failCode != 0 {
		return failAns, failCode
	}
	mergeCoverageSubmodulesWith(&ans, plan.committedSubs)
	curFiles := sortedEntryKeys(plan.curDiff)
	if len(curFiles) == 0 {
		return nothingToCoverAnswer(&ans, plan)
	}
	checkCoverageWaiverWith(top, commitRef, isHead, &ans, plan, runGit)
	if r.Loop == nil || len(r.Loop.Rounds) == 0 {
		return coverageWithoutRecordedRoundWith(top, commitRef, dir, r.Branch, &ans, plan.curDiff, curFiles, runGit)
	}
	last := r.Loop.Rounds[len(r.Loop.Rounds)-1]
	ans.Round = last.N
	if failAns, failCode, failed := validateLastCoverageRoundWith(last, dir, &ans); failed {
		return failAns, failCode
	}
	uncovered, err := uncoveredForRoundWith(ctx, top, commitRef, last, plan, runGit)
	if err != nil {
		failAns, code := ans.asUnknown("could not inspect git tree entries: "+err.Error(), "fix the git error and run `tsp findings coverage --cwd "+shellQuote(dir)+"` again")
		return failAns, code
	}
	uncovered = filterCrossBranchCovered(top, r.Branch, commitRef, plan.curDiff, uncovered, runGit)
	if len(uncovered) == 0 {
		return coveredRoundAnswer(&ans, r.Loop, plan.baseRef)
	}
	return notCoveredRoundAnswer(last, dir, &ans, uncovered)
}

func coverageDebtMessage(ans CoverageAnswer, dir string, round int, files []string) string {
	suffix := ""
	if ans.Waiver {
		suffix = " (waived via " + check.WaiverName + ": " + ans.WaiverReason + ")"
	} else if ans.OptOut {
		suffix = " (.no-testing-gate is present)"
	}
	if round > 0 {
		return fmt.Sprintf("production files changed since round %d (%s): run TSP, commit the changes, then run `%s`%s", round, quotePaths(files), recordCommand(dir), suffix)
	}
	return fmt.Sprintf("uncovered production files (%s): run TSP, commit the changes, then run `%s`%s", quotePaths(files), recordCommand(dir), suffix)
}
