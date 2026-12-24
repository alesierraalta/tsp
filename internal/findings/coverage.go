package findings

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/alesierraalta/tsp/internal/bench"
	"github.com/alesierraalta/tsp/internal/check"
	"github.com/alesierraalta/tsp/internal/gate"
	"github.com/alesierraalta/tsp/internal/state"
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

func resolveBase(top, explicit string) (string, error) {
	return resolveBaseWith(top, explicit, gitCov)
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

func mergeBaseOf(top, a, b string) (string, error) {
	return mergeBaseOfWith(top, a, b, gitCov)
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
func diffTreeDetailedWith(top, from, to string, runGit covGitFunc) (map[string]CoverageEntry, []string, error) {
	out, err := runGit(top, "diff-tree", "-r", "--no-renames", "--raw", "-z", from, to)
	if err != nil {
		return nil, nil, err
	}
	return parseDiffTreeRaw(out)
}

func diffTreeRootWith(top, commit string, runGit covGitFunc) (map[string]CoverageEntry, []string, error) {
	out, err := runGit(top, "diff-tree", "--root", "-r", "--no-renames", "--raw", "-z", "--no-commit-id", commit)
	if err != nil {
		return nil, nil, err
	}
	return parseDiffTreeRaw(out)
}

func parseDiffTreeRaw(out string) (map[string]CoverageEntry, []string, error) {
	entries := map[string]CoverageEntry{}
	subSet := map[string]bool{}
	fields := strings.Split(out, "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		meta, path := fields[i], fields[i+1]
		if path == "" || !strings.HasPrefix(meta, ":") {
			continue
		}
		parts := strings.Fields(meta[1:])
		if len(parts) < 5 {
			return nil, nil, fmt.Errorf("unexpected diff-tree record for %q", path)
		}
		if parts[0] == gate.GitlinkMode || parts[1] == gate.GitlinkMode {
			subSet[path] = true
			continue
		}
		if !gate.IsProductionSource(path) {
			continue
		}
		e := CoverageEntry{BaseMode: parts[0], HeadMode: parts[1], BaseOID: parts[2], HeadOID: parts[3]}
		if e.BaseMode == "000000" {
			e.BaseMode, e.BaseOID = "", ""
		}
		if e.HeadMode == "000000" {
			e.HeadMode, e.HeadOID = "", ""
		}
		entries[path] = e
	}
	return entries, sortedEntryKeys(subSet), nil
}

func diffTreeWith(top, from, to string, runGit covGitFunc) (map[string]CoverageEntry, error) {
	entries, _, err := diffTreeDetailedWith(top, from, to, runGit)
	return entries, err
}

func diffTree(top, from, to string) (map[string]CoverageEntry, error) {
	return diffTreeWith(top, from, to, gitCov)
}

func lsTreeWith(top, ref, path string, runGit covGitFunc) (mode, oid string, err error) {
	out, err := runGit(top, "ls-tree", "-z", ref, "--", path)
	if err != nil {
		return "", "", err
	}
	if out == "" {
		return "", "", nil
	}
	entry := strings.TrimSuffix(out, "\x00")
	header, _, ok := strings.Cut(entry, "\t")
	if !ok {
		return "", "", fmt.Errorf("unexpected ls-tree output for %q", path)
	}
	parts := strings.Fields(header)
	if len(parts) < 3 {
		return "", "", fmt.Errorf("unexpected ls-tree header for %q", path)
	}
	return parts[0], parts[2], nil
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

// threeWayMatchesHead checks whether a clean textual three-way merge of recorded base,
// recorded head and current base reproduces the current HEAD blob byte-for-byte with matching mode.
func threeWayMatchesHeadWith(top string, rec CoverageEntry, curBaseMode, curBaseOID, curHeadMode, curHeadOID string, runGit covGitFunc) bool {
	return threeWayMatchesHeadCtx(context.Background(), top, rec, curBaseMode, curBaseOID, curHeadMode, curHeadOID, runGit)
}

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

func uncommittedWith(top string, runGit covGitFunc) ([]string, []string) {
	out, err := runGit(top, "-c", "core.quotepath=false", "status", "--porcelain=v2", "-z", "--untracked-files=all", "--no-renames")
	if err != nil || out == "" {
		return []string{}, []string{}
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
	return sortedEntryKeys(seen), sortedEntryKeys(subSet)
}

func uncommittedProdFilesWith(top string, runGit covGitFunc) []string {
	files, _ := uncommittedWith(top, runGit)
	return files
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
	entries, err := diffTree(top, mb, commit)
	if err != nil {
		return nil, err
	}
	return &CoverageRecord{BaseRef: baseRef, MergeBase: mb, Entries: entries}, nil
}

// recordCoverage stores the branch's plumbing entries for a newly appended round, or updates
// the open round's coverage when re-recorded at a new commit (covering only what record judged).
func recordCoverage(top, start, since string, prevCount int, explicitSince bool, l *Loop) {
	if l == nil || len(l.Rounds) == 0 {
		return
	}
	idx := len(l.Rounds) - 1
	cov, err := captureBranchCoverage(top, start, "")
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
		roundCov, err = captureBranchCoverage(top, roundEnd, "")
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

type remoteTrackingRef struct {
	name  string
	short string
	sha   string
}

var errRemoteNotTrackingName = errors.New("remote is a URL or path, not a remote-tracking name")

func readRemoteTrackingRefsWith(top, remote string, runGit covGitFunc) ([]remoteTrackingRef, error) {
	if remote == "" || trackingRefFor(remote, "probe") == "" {
		return nil, errRemoteNotTrackingName
	}
	out, err := runGit(top, "for-each-ref", "--format=%(refname)%09%(objectname)", "refs/remotes/"+remote+"/")
	if err != nil {
		return nil, err
	}
	var refs []remoteTrackingRef
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		if len(parts) < 2 {
			continue
		}
		name, sha := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
		if name == "" || sha == "" {
			continue
		}
		refs = append(refs, remoteTrackingRef{name: name, short: strings.TrimPrefix(name, "refs/remotes/"), sha: sha})
	}
	return refs, nil
}

func destinationTrackingRefExists(refs []remoteTrackingRef, ref string) bool {
	if ref == "" {
		return false
	}
	for _, r := range refs {
		if r.name == ref {
			return true
		}
	}
	return false
}

func remoteRefShortForCommit(refs []remoteTrackingRef, sha string) string {
	best := ""
	for _, r := range refs {
		if r.sha != sha || strings.HasSuffix(r.short, "/HEAD") {
			continue
		}
		if best == "" || len(r.short) < len(best) {
			best = r.short
		}
	}
	return best
}

// newRemoteBranchNeededWith answers which production paths a push creating a remote branch publishes
// that no branch of that remote already holds. The new commits are one `rev-list --not --remotes=<remote>`
// (never a loop over refs); a non-merge commit contributes its changed paths, a merge commit only the
// paths whose tree entry differs from every parent, and each candidate is then compared by its FINAL
// content at the pushed commit against the maximal remote-held boundary commits (the parents just
// outside the unpublished set). Comparing final content, not per-commit diffs, is sound because a file
// changed and changed back to what the remote base holds publishes no new content; comparing against
// remote-held boundary commits (not a single guessed default branch) makes a branch cut from origin/dev
// answer only for its own commits.
func newRemoteBranchNeededWith(ctx context.Context, top, commitRef, remote string, refs []remoteTrackingRef, runGit covGitFunc) (map[string]CoverageEntry, string, string, error) {
	out, err := runGit(top, "rev-parse", "--verify", "--quiet", strings.TrimSpace(commitRef)+"^{commit}")
	if err != nil {
		return nil, "", "", err
	}
	sha := strings.TrimSpace(out)
	out, err = runGit(top, "rev-list", "--parents", sha, "--not", "--remotes="+remote)
	if err != nil {
		return nil, "", "", err
	}
	type unpublishedCommit struct {
		sha     string
		parents []string
	}
	var unpublished []unpublishedCommit
	uSet := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		c := unpublishedCommit{sha: fields[0]}
		if len(fields) > 1 {
			c.parents = append(c.parents, fields[1:]...)
		}
		unpublished = append(unpublished, c)
		uSet[c.sha] = true
	}
	if len(unpublished) == 0 {
		return map[string]CoverageEntry{}, "", "", nil
	}
	boundary := map[string]bool{}
	for _, c := range unpublished {
		for _, p := range c.parents {
			if !uSet[p] {
				boundary[p] = true
			}
		}
	}
	candidates := map[string]bool{}
	for _, c := range unpublished {
		if ctx.Err() != nil {
			return nil, "", "", ctx.Err()
		}
		var parentKeys []map[string]bool
		if len(c.parents) == 0 {
			entries, _, err := diffTreeRootWith(top, c.sha, runGit)
			if err != nil {
				return nil, "", "", err
			}
			keys := map[string]bool{}
			for p := range entries {
				keys[p] = true
			}
			parentKeys = append(parentKeys, keys)
		} else {
			for _, p := range c.parents {
				entries, _, err := diffTreeDetailedWith(top, p, c.sha, runGit)
				if err != nil {
					return nil, "", "", err
				}
				keys := map[string]bool{}
				for path := range entries {
					keys[path] = true
				}
				parentKeys = append(parentKeys, keys)
			}
		}
		if len(parentKeys) == 1 {
			for p := range parentKeys[0] {
				candidates[p] = true
			}
			continue
		}
		for p := range parentKeys[0] {
			differsFromAll := true
			for _, keys := range parentKeys[1:] {
				if !keys[p] {
					differsFromAll = false
					break
				}
			}
			if differsFromAll {
				candidates[p] = true
			}
		}
	}
	boundaryList := sortedEntryKeys(boundary)
	maximal := boundaryList
	if len(boundaryList) > 0 {
		args := append([]string{"merge-base", "--independent"}, boundaryList...)
		if out, err := runGit(top, args...); err == nil {
			seen := map[string]bool{}
			var independent []string
			for _, sha := range strings.Fields(out) {
				if !seen[sha] {
					seen[sha] = true
					independent = append(independent, sha)
				}
			}
			if len(independent) > 0 {
				sort.Strings(independent)
				maximal = independent
			}
		} else if ctx.Err() != nil {
			return nil, "", "", ctx.Err()
		}
	}
	primary, primaryRef := "", ""
	for _, base := range maximal {
		if primary == "" {
			primary = base
		}
		if short := remoteRefShortForCommit(refs, base); short != "" {
			primary, primaryRef = base, short
			break
		}
	}
	if primaryRef == "" {
		primaryRef = primary
	}
	needed := map[string]CoverageEntry{}
	for _, path := range sortedEntryKeys(candidates) {
		if ctx.Err() != nil {
			return nil, "", "", ctx.Err()
		}
		headMode, headOID, err := lsTreeWith(top, sha, path, runGit)
		if err != nil {
			return nil, "", "", err
		}
		if len(maximal) > 0 {
			equalsRemoteBase := false
			for _, base := range maximal {
				bm, bo, err := lsTreeWith(top, base, path, runGit)
				if err != nil {
					return nil, "", "", err
				}
				if bm == headMode && bo == headOID {
					equalsRemoteBase = true
					break
				}
			}
			if equalsRemoteBase {
				continue
			}
		}
		baseMode, baseOID := "", ""
		if primary != "" {
			baseMode, baseOID, err = lsTreeWith(top, primary, path, runGit)
			if err != nil {
				return nil, "", "", err
			}
		}
		needed[path] = CoverageEntry{BaseMode: baseMode, BaseOID: baseOID, HeadMode: headMode, HeadOID: headOID}
	}
	if len(needed) == 0 {
		return needed, "", "", nil
	}
	return needed, primary, primaryRef, nil
}

// mergedRemoteUnchangedPathsWith finds files whose final content at commitRef came unchanged from a
// merged parent branch that this remote already holds, so pushing an existing branch does not ask
// about code the remote already has. Merge parents after the first are the merged branches.
func mergedRemoteUnchangedPathsWith(ctx context.Context, top, commitRef, mergeBase, remote string, curDiff map[string]CoverageEntry, runGit covGitFunc) (map[string]bool, error) {
	out, err := runGit(top, "rev-list", "--merges", "--parents", commitRef, "--not", mergeBase)
	if err != nil {
		return nil, err
	}
	held := map[string]bool{}
	computeHeld := func(parent string) (bool, error) {
		if held, ok := held[parent]; ok {
			return held, nil
		}
		out, err := runGit(top, "rev-list", "--max-count=1", parent, "--not", "--remotes="+remote)
		if err != nil {
			return false, err
		}
		isHeld := strings.TrimSpace(out) == ""
		held[parent] = isHeld
		return isHeld, nil
	}
	drop := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		for _, parent := range fields[2:] {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			isHeld, err := computeHeld(parent)
			if err != nil {
				return nil, err
			}
			if !isHeld {
				continue
			}
			for path, final := range curDiff {
				if drop[path] {
					continue
				}
				pm, po, err := lsTreeWith(top, parent, path, runGit)
				if err != nil {
					return nil, err
				}
				if pm == final.HeadMode && po == final.HeadOID {
					drop[path] = true
				}
			}
		}
	}
	return drop, nil
}

func loadOtherBranchCoverage(top, currentBranch string, runGit covGitFunc) map[string]map[string]bool {
	common, err := runGit(top, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return nil
	}
	root, err := state.Root()
	if err != nil {
		return nil
	}
	sum := sha256.Sum256([]byte(filepath.Clean(strings.TrimSpace(common))))
	dir := filepath.Join(root, "findings", fmt.Sprintf("%x", sum[:8]))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	set := map[string]map[string]bool{}
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, ent.Name()))
		if err != nil {
			continue
		}
		var doc struct {
			Version int    `json:"version"`
			Branch  string `json:"branch"`
			Loop    *Loop  `json:"loop"`
		}
		if json.Unmarshal(b, &doc) != nil || doc.Version < 1 || doc.Version > 2 || doc.Branch == "" || doc.Branch == currentBranch || doc.Loop == nil {
			continue
		}
		for _, round := range doc.Loop.Rounds {
			cov := round.Coverage
			if cov == nil || cov.Scoped {
				continue
			}
			for path, e := range cov.Entries {
				if set[path] == nil {
					set[path] = map[string]bool{}
				}
				set[path][e.HeadMode+"\x00"+e.HeadOID] = true
			}
		}
	}
	return set
}

func filterCrossBranchCovered(top, currentBranch, commitRef string, curDiff map[string]CoverageEntry, paths []string, runGit covGitFunc) []string {
	if len(paths) == 0 {
		return paths
	}
	other := loadOtherBranchCoverage(top, currentBranch, runGit)
	if len(other) == 0 {
		return paths
	}
	var remaining []string
	for _, path := range paths {
		mode, oid := "", ""
		if e, ok := curDiff[path]; ok {
			mode, oid = e.HeadMode, e.HeadOID
		} else {
			m, o, err := lsTreeWith(top, commitRef, path, runGit)
			if err != nil {
				remaining = append(remaining, path)
				continue
			}
			mode, oid = m, o
		}
		if other[path][mode+"\x00"+oid] {
			continue
		}
		remaining = append(remaining, path)
	}
	return remaining
}

func uncoveredPathsForNeededCtx(ctx context.Context, top, _ string, rec *CoverageRecord, needed map[string]CoverageEntry, runGit covGitFunc) ([]string, error) {
	var uncovered []string
	for _, path := range sortedEntryKeys(needed) {
		curEntry := needed[path]
		recEntry, ok := rec.Entries[path]
		if !ok {
			uncovered = append(uncovered, path)
			continue
		}
		if curEntry.HeadMode == recEntry.HeadMode && curEntry.HeadOID == recEntry.HeadOID {
			continue
		}
		if threeWayMatchesHeadCtx(ctx, top, recEntry, curEntry.BaseMode, curEntry.BaseOID, curEntry.HeadMode, curEntry.HeadOID, runGit) {
			continue
		}
		uncovered = append(uncovered, path)
	}
	return uncovered, nil
}

func uncoveredPathsWith(top string, rec *CoverageRecord, curDiff map[string]CoverageEntry, runGit covGitFunc) ([]string, error) {
	return uncoveredPathsForRefCtx(context.Background(), top, "HEAD", rec, curDiff, runGit)
}

func uncoveredPathsForRefCtx(ctx context.Context, top, commitRef string, rec *CoverageRecord, curDiff map[string]CoverageEntry, runGit covGitFunc) ([]string, error) {
	union := make(map[string]struct{}, len(rec.Entries)+len(curDiff))
	for p := range rec.Entries {
		union[p] = struct{}{}
	}
	for p := range curDiff {
		union[p] = struct{}{}
	}
	var uncovered []string
	for _, p := range sortedEntryKeys(union) {
		recEntry, inRec := rec.Entries[p]
		curEntry, inCur := curDiff[p]
		if !inRec {
			uncovered = append(uncovered, p)
			continue
		}
		if !inCur {
			mode, oid, err := lsTreeWith(top, commitRef, p, runGit)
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

type coverageOptions struct {
	newRemoteBranch bool
	remote          string
	remoteRefs      []remoteTrackingRef
	compareNote     string
	mergeRemote     string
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
	setUnknown := func(reason, msg string) (CoverageAnswer, int) {
		ans.State, ans.Exit, ans.Reason, ans.Message = CoverageUnknown, ExitUnknown, reason, msg
		return ans, ExitUnknown
	}

	top, err := runGit(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return setUnknown("not a git repository", "run this command inside a git repository")
	}
	top = strings.TrimSpace(top)
	if isHead {
		var uncommittedSubs []string
		ans.UncommittedFiles, uncommittedSubs = uncommittedWith(top, runGit)
		ans.Submodules = append(ans.Submodules, uncommittedSubs...)
	}

	gs, gateErr := check.ResolveGate(top, check.Deps{})
	ans.Gate, ans.GateReason, ans.OptOut = gs.Decision.Level, gs.Decision.Reason, gs.OptOut
	if gateErr != nil {
		if ans.GateReason == "" {
			ans.GateReason = gateErr.Error()
		}
		return setUnknown(gateErr.Error(), gateErr.Error())
	}

	r, _, _, loadErr := loadForBranchWithGit(top, branch, func(d string, args ...string) (string, error) {
		out, err := runGit(d, args...)
		return strings.TrimSpace(out), err
	})
	if loadErr != nil {
		if NoRecord(loadErr) {
			return setUnknown(loadErr.Error(), "switch to a branch, run TSP, then run `"+recordCommand(dir)+"`")
		}
		return setUnknown(loadErr.Error(), "inspect or repair the findings registry; coverage cannot be confirmed while it is unreadable")
	}
	ans.Branch = r.Branch

	var baseRef, mb string
	var curDiff map[string]CoverageEntry
	var committedSubs []string
	newBranchComparison := false
	if opts != nil && opts.newRemoteBranch {
		needed, primary, primaryRef, buildErr := newRemoteBranchNeededWith(ctx, top, commitRef, opts.remote, opts.remoteRefs, runGit)
		if buildErr != nil && ctx.Err() != nil {
			return setUnknown("could not read unpublished commits: "+buildErr.Error(), buildErr.Error())
		}
		if buildErr != nil {
			opts = &coverageOptions{compareNote: fmt.Sprintf("could not compute unpublished commits for %s; compared with default base (git failed: %v)", opts.remote, buildErr)}
		} else {
			newBranchComparison = true
			baseRef = primaryRef
			mb = primary
			curDiff = needed
			ans.Base = baseRef
			ans.MergeBase = mb
			if baseRef != "" {
				ans.comparedWith = fmt.Sprintf("unpublished commits on %s against %s", opts.remote, baseRef)
			}
		}
	}
	waiverDiff := curDiff
	if !newBranchComparison {
		baseRef, err = resolveBaseWith(top, strings.TrimSpace(explicitBase), runGit)
		if err != nil {
			return setUnknown(err.Error(), "pass the base branch: `"+coverageCommand(dir)+"`")
		}
		ans.Base = baseRef

		mb, err = mergeBaseOfWith(top, baseRef, commitRef, runGit)
		if err != nil {
			return setUnknown(err.Error(), "no common ancestor with "+baseRef+": pass the right base with `"+coverageCommand(dir)+"`")
		}
		ans.MergeBase = mb

		curDiff, committedSubs, err = diffTreeDetailedWith(top, mb, commitRef, runGit)
		if err != nil {
			return setUnknown("could not read the branch production diff: "+err.Error(), "fix the git error and run `tsp findings coverage --cwd "+shellQuote(dir)+"` again")
		}
		waiverDiff = curDiff
		if opts != nil && opts.mergeRemote != "" {
			waiverDiff = make(map[string]CoverageEntry, len(curDiff))
			for path, entry := range curDiff {
				waiverDiff[path] = entry
			}
			drop, dropErr := mergedRemoteUnchangedPathsWith(ctx, top, commitRef, mb, opts.mergeRemote, curDiff, runGit)
			if dropErr != nil && ctx.Err() != nil {
				return setUnknown("could not inspect merged remote branches: "+dropErr.Error(), dropErr.Error())
			}
			if dropErr != nil {
				ans.comparedWith = fmt.Sprintf("default base %s (could not inspect merged branches on %s: %v)", baseRef, opts.mergeRemote, dropErr)
			} else {
				for path := range drop {
					delete(curDiff, path)
				}
			}
		}
		if ans.comparedWith == "" && opts != nil && opts.compareNote != "" {
			ans.comparedWith = opts.compareNote + " (default base " + baseRef + ")"
		}
		if ans.comparedWith == "" {
			ans.comparedWith = baseRef
		}
	}
	if len(committedSubs) > 0 {
		subSet := map[string]bool{}
		for _, sub := range append(ans.Submodules, committedSubs...) {
			if sub != "" {
				subSet[sub] = true
			}
		}
		ans.Submodules = sortedEntryKeys(subSet)
	}
	curFiles := sortedEntryKeys(curDiff)
	waiverFiles := sortedEntryKeys(waiverDiff)
	if len(curFiles) > 0 {
		if reason, ok := check.Waived(top, waiverFiles, check.Deps{ReadFile: commitWaiverReaderWith(top, commitRef, isHead, waiverDiff, runGit)}); ok {
			ans.Waiver, ans.WaiverReason = true, reason
		}
	}
	if len(curFiles) == 0 {
		ans.State, ans.Exit = CoverageNothingToCover, ExitNothingToCover
		if newBranchComparison {
			ans.Reason = "no production source is published that " + opts.remote + " does not already hold"
			ans.Message = ans.Reason
		} else {
			ans.Reason = "no production source changed against " + baseRef
			ans.Message = "nothing to cover: no production source changed against " + baseRef
		}
		return ans, ExitNothingToCover
	}
	if r.Loop == nil || len(r.Loop.Rounds) == 0 {
		uncovered := filterCrossBranchCovered(top, r.Branch, commitRef, curDiff, curFiles, runGit)
		if len(uncovered) == 0 {
			ans.State, ans.Exit = CoverageCovered, ExitCovered
			ans.Reason = "recorded coverage under another local branch matches every pushed production file"
			ans.Message = "covered by recorded coverage on another branch"
			return ans, ExitCovered
		}
		ans.State, ans.Exit, ans.UncoveredFiles = CoverageNotCovered, ExitNotCovered, uncovered
		ans.Reason = "no TSP round is recorded for branch " + r.Branch
		ans.Message = coverageDebtMessage(ans, dir, 0, uncovered)
		return ans, ExitNotCovered
	}

	last := r.Loop.Rounds[len(r.Loop.Rounds)-1]
	ans.Round = last.N
	if last.Coverage == nil {
		reason := "the last recorded round has no stored coverage entries"
		return setUnknown(reason, reason+"; run TSP and then `"+recordCommand(dir)+"`")
	}
	if last.Coverage.Scoped {
		reason := fmt.Sprintf("round %d only covered a partial scope, so full branch coverage cannot be confirmed", last.N)
		return setUnknown(reason, reason+"; run TSP on the full branch and then `"+recordCommand(dir)+"`")
	}

	var uncovered []string
	if newBranchComparison {
		uncovered, err = uncoveredPathsForNeededCtx(ctx, top, commitRef, last.Coverage, curDiff, runGit)
	} else {
		uncovered, err = uncoveredPathsForRefCtx(ctx, top, commitRef, last.Coverage, curDiff, runGit)
	}
	if err != nil {
		return setUnknown("could not inspect git tree entries: "+err.Error(), "fix the git error and run `tsp findings coverage --cwd "+shellQuote(dir)+"` again")
	}
	uncovered = filterCrossBranchCovered(top, r.Branch, commitRef, curDiff, uncovered, runGit)
	if len(uncovered) == 0 {
		ans.State, ans.Exit = CoverageCovered, ExitCovered
		ans.Reason = fmt.Sprintf("round %d covers the current production diff against %s", last.N, baseRef)
		ans.Message = fmt.Sprintf("covered by round %d", last.N)
		return ans, ExitCovered
	}
	ans.State, ans.Exit, ans.UncoveredFiles = CoverageNotCovered, ExitNotCovered, uncovered
	ans.Reason = fmt.Sprintf("production files changed since round %d: %s", last.N, quotePaths(uncovered))
	ans.Message = coverageDebtMessage(ans, dir, last.N, uncovered)
	return ans, ExitNotCovered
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
