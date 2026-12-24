package findings

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
)

type coverageOptions struct {
	newRemoteBranch bool
	remote          string
	remoteRefs      []remoteTrackingRef
	compareNote     string
	mergeRemote     string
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

type unpublishedCommit struct {
	sha     string
	parents []string
}

func listUnpublishedCommitsWith(top, commitRef, remote string, runGit covGitFunc) (string, []unpublishedCommit, error) {
	out, err := runGit(top, "rev-parse", "--verify", "--quiet", strings.TrimSpace(commitRef)+"^{commit}")
	if err != nil {
		return "", nil, err
	}
	sha := strings.TrimSpace(out)
	out, err = runGit(top, "rev-list", "--parents", sha, "--not", "--remotes="+remote)
	if err != nil {
		return "", nil, err
	}
	var commits []unpublishedCommit
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		c := unpublishedCommit{sha: fields[0]}
		if len(fields) > 1 {
			c.parents = append(c.parents, fields[1:]...)
		}
		commits = append(commits, c)
	}
	return sha, commits, nil
}

func diffTreeRootWith(top, commit string, runGit covGitFunc) (map[string]CoverageEntry, []string, error) {
	return diffTreeRawWith(top, runGit, "--root", "-r", "--no-renames", "--raw", "-z", "--no-commit-id", commit)
}

func entryPathSet(entries map[string]CoverageEntry) map[string]bool {
	keys := map[string]bool{}
	for path := range entries {
		keys[path] = true
	}
	return keys
}

func changedPathSetsForCommitWith(ctx context.Context, top string, c unpublishedCommit, runGit covGitFunc) ([]map[string]bool, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if len(c.parents) == 0 {
		entries, _, err := diffTreeRootWith(top, c.sha, runGit)
		if err != nil {
			return nil, err
		}
		return []map[string]bool{entryPathSet(entries)}, nil
	}
	var sets []map[string]bool
	for _, parent := range c.parents {
		entries, _, err := diffTreeDetailedWith(top, parent, c.sha, runGit)
		if err != nil {
			return nil, err
		}
		sets = append(sets, entryPathSet(entries))
	}
	return sets, nil
}

func pathInEverySet(path string, sets []map[string]bool) bool {
	for _, keys := range sets[1:] {
		if !keys[path] {
			return false
		}
	}
	return true
}

func mergeCandidatePaths(candidates map[string]bool, sets []map[string]bool) {
	if len(sets) == 1 {
		for path := range sets[0] {
			candidates[path] = true
		}
		return
	}
	for path := range sets[0] {
		if pathInEverySet(path, sets) {
			candidates[path] = true
		}
	}
}

func collectCandidatePathsWith(ctx context.Context, top string, commits []unpublishedCommit, runGit covGitFunc) (map[string]bool, error) {
	candidates := map[string]bool{}
	for _, c := range commits {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		sets, err := changedPathSetsForCommitWith(ctx, top, c, runGit)
		if err != nil {
			return nil, err
		}
		mergeCandidatePaths(candidates, sets)
	}
	return candidates, nil
}

// remoteHeldBoundaryParents names the parents just outside the unpublished commit set: those
// commits are already reachable from this remote's tracking refs.
func remoteHeldBoundaryParents(commits []unpublishedCommit) []string {
	unpublished := map[string]bool{}
	for _, c := range commits {
		unpublished[c.sha] = true
	}
	boundary := map[string]bool{}
	for _, c := range commits {
		for _, parent := range c.parents {
			if !unpublished[parent] {
				boundary[parent] = true
			}
		}
	}
	return sortedEntryKeys(boundary)
}

func maximalBoundariesWith(ctx context.Context, top string, boundaryList []string, runGit covGitFunc) ([]string, error) {
	if len(boundaryList) == 0 {
		return boundaryList, nil
	}
	args := append([]string{"merge-base", "--independent"}, boundaryList...)
	out, err := runGit(top, args...)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return boundaryList, nil
	}
	seen := map[string]bool{}
	var independent []string
	for _, sha := range strings.Fields(out) {
		if !seen[sha] {
			seen[sha] = true
			independent = append(independent, sha)
		}
	}
	if len(independent) == 0 {
		return boundaryList, nil
	}
	sort.Strings(independent)
	return independent, nil
}

func choosePrimaryBase(refs []remoteTrackingRef, maximal []string) (string, string) {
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
	return primary, primaryRef
}

func entryMatchesAnyCommitWith(top, path, mode, oid string, commits []string, runGit covGitFunc) (bool, error) {
	for _, commit := range commits {
		commitMode, commitOID, err := lsTreeWith(top, commit, path, runGit)
		if err != nil {
			return false, err
		}
		if commitMode == mode && commitOID == oid {
			return true, nil
		}
	}
	return false, nil
}

func neededEntryForPathWith(ctx context.Context, top, sha, path string, maximal []string, primary string, runGit covGitFunc) (CoverageEntry, bool, error) {
	if ctx.Err() != nil {
		return CoverageEntry{}, false, ctx.Err()
	}
	headMode, headOID, err := lsTreeWith(top, sha, path, runGit)
	if err != nil {
		return CoverageEntry{}, false, err
	}
	if len(maximal) > 0 {
		matches, err := entryMatchesAnyCommitWith(top, path, headMode, headOID, maximal, runGit)
		if err != nil {
			return CoverageEntry{}, false, err
		}
		if matches {
			return CoverageEntry{}, false, nil
		}
	}
	baseMode, baseOID := "", ""
	if primary != "" {
		baseMode, baseOID, err = lsTreeWith(top, primary, path, runGit)
		if err != nil {
			return CoverageEntry{}, false, err
		}
	}
	return CoverageEntry{BaseMode: baseMode, BaseOID: baseOID, HeadMode: headMode, HeadOID: headOID}, true, nil
}

func neededEntriesWith(ctx context.Context, top, sha string, candidates, maximal []string, primary string, runGit covGitFunc) (map[string]CoverageEntry, error) {
	needed := map[string]CoverageEntry{}
	for _, path := range candidates {
		entry, keep, err := neededEntryForPathWith(ctx, top, sha, path, maximal, primary, runGit)
		if err != nil {
			return nil, err
		}
		if keep {
			needed[path] = entry
		}
	}
	return needed, nil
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
	sha, commits, err := listUnpublishedCommitsWith(top, commitRef, remote, runGit)
	if err != nil {
		return nil, "", "", err
	}
	if len(commits) == 0 {
		return map[string]CoverageEntry{}, "", "", nil
	}
	candidates, err := collectCandidatePathsWith(ctx, top, commits, runGit)
	if err != nil {
		return nil, "", "", err
	}
	boundaryList := remoteHeldBoundaryParents(commits)
	maximal, err := maximalBoundariesWith(ctx, top, boundaryList, runGit)
	if err != nil {
		return nil, "", "", err
	}
	primary, primaryRef := choosePrimaryBase(refs, maximal)
	needed, err := neededEntriesWith(ctx, top, sha, sortedEntryKeys(candidates), maximal, primary, runGit)
	if err != nil {
		return nil, "", "", err
	}
	if len(needed) == 0 {
		return needed, "", "", nil
	}
	return needed, primary, primaryRef, nil
}

func mergeCommitParentsWith(top, commitRef, mergeBase string, runGit covGitFunc) ([][]string, error) {
	out, err := runGit(top, "rev-list", "--merges", "--parents", commitRef, "--not", mergeBase)
	if err != nil {
		return nil, err
	}
	var rows [][]string
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 {
			continue
		}
		rows = append(rows, fields)
	}
	return rows, nil
}

func remoteHoldsCommitWith(ctx context.Context, top, remote, commit string, held map[string]bool, runGit covGitFunc) (bool, error) {
	if isHeld, ok := held[commit]; ok {
		return isHeld, nil
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	out, err := runGit(top, "rev-list", "--max-count=1", commit, "--not", "--remotes="+remote)
	if err != nil {
		return false, err
	}
	isHeld := strings.TrimSpace(out) == ""
	held[commit] = isHeld
	return isHeld, nil
}

func dropPathsMatchingCommitWith(top, commit string, curDiff map[string]CoverageEntry, drop map[string]bool, runGit covGitFunc) error {
	for path, final := range curDiff {
		if drop[path] {
			continue
		}
		commitMode, commitOID, err := lsTreeWith(top, commit, path, runGit)
		if err != nil {
			return err
		}
		if commitMode == final.HeadMode && commitOID == final.HeadOID {
			drop[path] = true
		}
	}
	return nil
}

func applyMergedParentWith(ctx context.Context, top, remote, parent string, curDiff map[string]CoverageEntry, drop, held map[string]bool, runGit covGitFunc) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	isHeld, err := remoteHoldsCommitWith(ctx, top, remote, parent, held, runGit)
	if err != nil {
		return err
	}
	if !isHeld {
		return nil
	}
	return dropPathsMatchingCommitWith(top, parent, curDiff, drop, runGit)
}

// mergedRemoteUnchangedPathsWith finds files whose final content at commitRef came unchanged from a
// merged parent branch that this remote already holds, so pushing an existing branch does not ask
// about code the remote already has. Merge parents after the first are the merged branches.
func mergedRemoteUnchangedPathsWith(ctx context.Context, top, commitRef, mergeBase, remote string, curDiff map[string]CoverageEntry, runGit covGitFunc) (map[string]bool, error) {
	rows, err := mergeCommitParentsWith(top, commitRef, mergeBase, runGit)
	if err != nil {
		return nil, err
	}
	held := map[string]bool{}
	drop := map[string]bool{}
	for _, fields := range rows {
		for _, parent := range fields[2:] {
			if err := applyMergedParentWith(ctx, top, remote, parent, curDiff, drop, held, runGit); err != nil {
				return nil, err
			}
		}
	}
	return drop, nil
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

type coverageDiffPlan struct {
	baseRef       string
	mb            string
	curDiff       map[string]CoverageEntry
	waiverDiff    map[string]CoverageEntry
	committedSubs []string
	newBranch     bool
	remote        string
}

func cloneCoverageEntries(src map[string]CoverageEntry) map[string]CoverageEntry {
	dst := make(map[string]CoverageEntry, len(src))
	for path, entry := range src {
		dst[path] = entry
	}
	return dst
}

func dropCoverageEntries(curDiff map[string]CoverageEntry, drop map[string]bool) {
	for path := range drop {
		delete(curDiff, path)
	}
}

func newBranchDiffPlanWith(ctx context.Context, top, commitRef string, opts *coverageOptions, ans *CoverageAnswer, runGit covGitFunc) (coverageDiffPlan, *coverageOptions, CoverageAnswer, int) {
	needed, primary, primaryRef, buildErr := newRemoteBranchNeededWith(ctx, top, commitRef, opts.remote, opts.remoteRefs, runGit)
	if buildErr != nil && ctx.Err() != nil {
		failAns, code := ans.asUnknown("could not read unpublished commits: "+buildErr.Error(), buildErr.Error())
		return coverageDiffPlan{}, nil, failAns, code
	}
	if buildErr != nil {
		return coverageDiffPlan{}, &coverageOptions{compareNote: fmt.Sprintf("could not compute unpublished commits for %s; compared with default base (git failed: %v)", opts.remote, buildErr)}, CoverageAnswer{}, 0
	}
	plan := coverageDiffPlan{baseRef: primaryRef, mb: primary, curDiff: needed, waiverDiff: needed, newBranch: true, remote: opts.remote}
	return plan, nil, CoverageAnswer{}, 0
}

func filterMergedRemoteDiffWith(ctx context.Context, top, commitRef, remote string, plan coverageDiffPlan, ans *CoverageAnswer, runGit covGitFunc) (coverageDiffPlan, CoverageAnswer, int) {
	plan.waiverDiff = cloneCoverageEntries(plan.curDiff)
	drop, dropErr := mergedRemoteUnchangedPathsWith(ctx, top, commitRef, plan.mb, remote, plan.curDiff, runGit)
	if dropErr != nil && ctx.Err() != nil {
		failAns, code := ans.asUnknown("could not inspect merged remote branches: "+dropErr.Error(), dropErr.Error())
		return coverageDiffPlan{}, failAns, code
	}
	if dropErr != nil {
		ans.comparedWith = fmt.Sprintf("default base %s (could not inspect merged branches on %s: %v)", plan.baseRef, remote, dropErr)
	} else {
		dropCoverageEntries(plan.curDiff, drop)
	}
	return plan, CoverageAnswer{}, 0
}

func setDefaultComparedWith(ans *CoverageAnswer, baseRef string, opts *coverageOptions) {
	if ans.comparedWith == "" && opts != nil && opts.compareNote != "" {
		ans.comparedWith = opts.compareNote + " (default base " + baseRef + ")"
	}
	if ans.comparedWith == "" {
		ans.comparedWith = baseRef
	}
}

func defaultDiffPlanWith(ctx context.Context, top, commitRef, dir, explicitBase string, opts *coverageOptions, ans *CoverageAnswer, runGit covGitFunc) (coverageDiffPlan, CoverageAnswer, int) {
	baseRef, err := resolveBaseWith(top, strings.TrimSpace(explicitBase), runGit)
	if err != nil {
		failAns, code := ans.asUnknown(err.Error(), "pass the base branch: `"+coverageCommand(dir)+"`")
		return coverageDiffPlan{}, failAns, code
	}
	ans.Base = baseRef

	mb, err := mergeBaseOfWith(top, baseRef, commitRef, runGit)
	if err != nil {
		failAns, code := ans.asUnknown(err.Error(), "no common ancestor with "+baseRef+": pass the right base with `"+coverageCommand(dir)+"`")
		return coverageDiffPlan{}, failAns, code
	}
	ans.MergeBase = mb

	curDiff, committedSubs, err := diffTreeDetailedWith(top, mb, commitRef, runGit)
	if err != nil {
		failAns, code := ans.asUnknown("could not read the branch production diff: "+err.Error(), "fix the git error and run `tsp findings coverage --cwd "+shellQuote(dir)+"` again")
		return coverageDiffPlan{}, failAns, code
	}
	plan := coverageDiffPlan{baseRef: baseRef, mb: mb, curDiff: curDiff, waiverDiff: curDiff, committedSubs: committedSubs}
	if opts != nil && opts.mergeRemote != "" {
		filtered, failAns, code := filterMergedRemoteDiffWith(ctx, top, commitRef, opts.mergeRemote, plan, ans, runGit)
		if code != 0 {
			return coverageDiffPlan{}, failAns, code
		}
		plan = filtered
	}
	setDefaultComparedWith(ans, baseRef, opts)
	return plan, CoverageAnswer{}, 0
}

func planCoverageDiffWith(ctx context.Context, top, commitRef, dir, explicitBase string, opts *coverageOptions, ans *CoverageAnswer, runGit covGitFunc) (coverageDiffPlan, CoverageAnswer, int) {
	if opts != nil && opts.newRemoteBranch {
		plan, fallback, failAns, code := newBranchDiffPlanWith(ctx, top, commitRef, opts, ans, runGit)
		if code != 0 {
			return coverageDiffPlan{}, failAns, code
		}
		if fallback == nil {
			ans.Base = plan.baseRef
			ans.MergeBase = plan.mb
			if plan.baseRef != "" {
				ans.comparedWith = fmt.Sprintf("unpublished commits on %s against %s", opts.remote, plan.baseRef)
			}
			return plan, CoverageAnswer{}, 0
		}
		opts = fallback
	}
	return defaultDiffPlanWith(ctx, top, commitRef, dir, explicitBase, opts, ans, runGit)
}
