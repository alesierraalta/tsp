package findings

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
)

type coverageOptions struct {
	remoteHeld      bool
	newRemoteBranch bool
	remote          string
	remoteRefs      []remoteTrackingRef
	remoteBranch    string
	compareNote     string
	mergeRemote     string
}

type remoteTrackingRef struct {
	name   string
	short  string
	sha    string
	symref string
}

var errRemoteNotTrackingName = errors.New("remote is a URL or path, not a remote-tracking name")

func readRemoteTrackingRefsWith(top, remote string, runGit covGitFunc) ([]remoteTrackingRef, error) {
	if remote == "" || trackingRefFor(remote, "probe") == "" {
		return nil, errRemoteNotTrackingName
	}
	out, err := runGit(top, "for-each-ref", "--format=%(refname)%09%(objectname)%09%(symref)", "refs/remotes/"+remote+"/")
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
		symref := ""
		if len(parts) >= 3 {
			symref = strings.TrimSpace(parts[2])
		}
		refs = append(refs, remoteTrackingRef{name: name, short: strings.TrimPrefix(name, "refs/remotes/"), sha: sha, symref: symref})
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

func remoteRefsExcept(refs []remoteTrackingRef, excludeRef string) []remoteTrackingRef {
	out := make([]remoteTrackingRef, 0, len(refs))
	for _, r := range refs {
		if excludeRef != "" && r.name == excludeRef {
			continue
		}
		out = append(out, r)
	}
	return out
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

var integrationBranchNames = map[string]bool{
	"main": true, "master": true, "dev": true, "develop": true, "development": true, "trunk": true,
}

func remoteHeldDefaultBranch(opts *coverageOptions) string {
	if opts == nil || opts.remote == "" {
		return ""
	}
	headName := "refs/remotes/" + opts.remote + "/HEAD"
	prefix := "refs/remotes/" + opts.remote + "/"
	for _, r := range opts.remoteRefs {
		if r.name == headName && r.symref != "" && strings.HasPrefix(r.symref, prefix) {
			return strings.TrimPrefix(r.symref, prefix)
		}
	}
	return ""
}

func isIntegrationRemoteRef(r remoteTrackingRef, remote, defaultBranch string) bool {
	prefix := "refs/remotes/" + remote + "/"
	if !strings.HasPrefix(r.name, prefix) {
		return false
	}
	b := strings.TrimPrefix(r.name, prefix)
	if b == "HEAD" {
		return defaultBranch != ""
	}
	if defaultBranch != "" && b == defaultBranch {
		return true
	}
	return remote == "origin" && integrationBranchNames[b]
}

func remoteAncestorsWith(top, sha, remote string, runGit covGitFunc) (map[string]bool, error) {
	out, err := runGit(top, "for-each-ref", "--merged="+sha, "--format=%(refname)", "refs/remotes/"+remote+"/")
	if err != nil {
		return nil, err
	}
	ancestors := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		if name := strings.TrimSpace(line); name != "" {
			ancestors[name] = true
		}
	}
	return ancestors, nil
}

// heldRemoteRefsForTipWith keeps the remote refs that hold commits for a branch at sha: every
// integration branch, plus non-integration branches that are ancestors of (or equal to) sha.
// Remote branches that contain sha as a strict descendant, or diverge from it (such as a child cut
// from an older parent tip), do not count unless they are integration branches.
func heldRemoteRefsForTipWith(top, sha string, opts *coverageOptions, runGit covGitFunc) ([]remoteTrackingRef, error) {
	ownRef := trackingRefFor(opts.remote, opts.remoteBranch)
	ownSha := ""
	for _, r := range opts.remoteRefs {
		if ownRef != "" && r.name == ownRef {
			ownSha = r.sha
			break
		}
	}
	defaultBranch := remoteHeldDefaultBranch(opts)
	ancestors, err := remoteAncestorsWith(top, sha, opts.remote, runGit)
	if err != nil {
		return nil, err
	}
	held := make([]remoteTrackingRef, 0, len(opts.remoteRefs))
	for _, r := range opts.remoteRefs {
		if ownRef != "" && r.name == ownRef {
			continue
		}
		if isIntegrationRemoteRef(r, opts.remote, defaultBranch) {
			held = append(held, r)
			continue
		}
		// A branch at the same commit as this branch's own remote copy still contains its tip
		// once the local branch has moved on, so it does not count as holding older work.
		if ownSha != "" && ownSha != sha && r.sha == ownSha {
			continue
		}
		// A non-integration branch at the very same commit is a descendant containing this
		// branch's tip, so it does not hold the branch's commits while judging an existing
		// branch. The first push of a new branch keeps #834's answer: a commit already held
		// under another remote branch name publishes nothing new.
		if r.sha == sha && !opts.newRemoteBranch {
			continue
		}
		if ancestors[r.name] {
			held = append(held, r)
		}
	}
	return held, nil
}

func resolveCommitWith(top, commitRef string, runGit covGitFunc) (string, error) {
	out, err := runGit(top, "rev-parse", "--verify", "--quiet", strings.TrimSpace(commitRef)+"^{commit}")
	if err != nil {
		return "", err
	}
	sha := strings.TrimSpace(out)
	if sha == "" {
		return "", fmt.Errorf("commit %q did not resolve", commitRef)
	}
	return sha, nil
}

type unpublishedCommit struct {
	sha     string
	parents []string
}

func listUnpublishedCommitsWith(top, sha string, heldRefs []remoteTrackingRef, runGit covGitFunc) ([]unpublishedCommit, error) {
	if len(heldRefs) == 0 {
		return nil, errors.New("no remote branches held by the remote")
	}
	args := []string{"rev-list", "--parents", sha, "--not"}
	for _, r := range heldRefs {
		args = append(args, r.name)
	}
	out, err := runGit(top, args...)
	if err != nil {
		return nil, err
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
	return commits, nil
}

func diffTreeRootWith(top, commit string, runGit covGitFunc) (map[string]CoverageEntry, []string, error) {
	return diffTreeRawWith(top, runGit, "--root", "-r", "--no-renames", "--raw", "-z", "--no-commit-id", commit)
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

func entryMatchesAnyCommitWith(top, path, mode, oid string, commits []string, trees treeCache, runGit covGitFunc) (bool, error) {
	for _, commit := range commits {
		commitMode, commitOID, err := trees.lookup(top, commit, path, runGit)
		if err != nil {
			return false, err
		}
		if commitMode == mode && commitOID == oid {
			return true, nil
		}
	}
	return false, nil
}

func filterNeededEntriesWith(top string, changed map[string]CoverageEntry, maximal []string, runGit covGitFunc) (map[string]CoverageEntry, error) {
	needed := map[string]CoverageEntry{}
	trees := treeCache{}
	for path, entry := range changed {
		if len(maximal) > 0 {
			matches, err := entryMatchesAnyCommitWith(top, path, entry.HeadMode, entry.HeadOID, maximal, trees, runGit)
			if err != nil {
				return nil, err
			}
			if matches {
				continue
			}
		}
		needed[path] = entry
	}
	return needed, nil
}

func preferredHeldRefShort(refs []remoteTrackingRef, remote, defaultBranch string) string {
	best, bestScore := "", -1
	for _, r := range refs {
		score := 0
		if !strings.HasSuffix(r.short, "/HEAD") {
			score++
			if isIntegrationRemoteRef(r, remote, defaultBranch) {
				score += 2
			}
		}
		if score > bestScore || (score == bestScore && (best == "" || len(r.short) < len(best) || (len(r.short) == len(best) && r.short < best))) {
			best, bestScore = r.short, score
		}
	}
	return best
}

func chooseContainingRefShortWith(top, sha string, opts *coverageOptions, held []remoteTrackingRef, runGit covGitFunc) (string, error) {
	out, err := runGit(top, "for-each-ref", "--contains", sha, "--format=%(refname)", "refs/remotes/"+opts.remote+"/")
	if err != nil {
		return "", err
	}
	contains := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		if name := strings.TrimSpace(line); name != "" {
			contains[name] = true
		}
	}
	defaultBranch := remoteHeldDefaultBranch(opts)
	var candidates []remoteTrackingRef
	for _, r := range held {
		if contains[r.name] {
			candidates = append(candidates, r)
		}
	}
	if len(candidates) == 0 {
		candidates = held
	}
	return preferredHeldRefShort(candidates, opts.remote, defaultBranch), nil
}

// remoteHeldNeededWith answers which production paths a commit publishes that no branch of that
// remote already holds. The unpublished commits are one `rev-list --not <held refs>` (never a loop
// over refs or commits); candidate paths are one diff against the chosen primary base, and a path
// whose final content already sits on any maximal held boundary commit is dropped. Comparing final
// content is sound because a file changed and changed back to what the remote base holds publishes
// no new content.
func remoteHeldNeededWith(ctx context.Context, top, commitRef string, opts *coverageOptions, runGit covGitFunc) (map[string]CoverageEntry, string, string, error) {
	sha, err := resolveCommitWith(top, commitRef, runGit)
	if err != nil {
		return nil, "", "", err
	}
	held, err := heldRemoteRefsForTipWith(top, sha, opts, runGit)
	if err != nil {
		return nil, "", "", err
	}
	if len(held) == 0 {
		return nil, "", "", errors.New("no remote branches held by the remote")
	}
	commits, err := listUnpublishedCommitsWith(top, sha, held, runGit)
	if err != nil {
		return nil, "", "", err
	}
	if len(commits) == 0 {
		primaryRef, err := chooseContainingRefShortWith(top, sha, opts, held, runGit)
		if err != nil {
			return nil, "", "", err
		}
		return map[string]CoverageEntry{}, sha, primaryRef, nil
	}
	boundaryList := remoteHeldBoundaryParents(commits)
	maximal, err := maximalBoundariesWith(ctx, top, boundaryList, runGit)
	if err != nil {
		return nil, "", "", err
	}
	if len(maximal) == 0 {
		entries, _, err := diffTreeRootWith(top, sha, runGit)
		if err != nil {
			return nil, "", "", err
		}
		needed, err := filterNeededEntriesWith(top, entries, nil, runGit)
		if err != nil {
			return nil, "", "", err
		}
		return needed, sha, preferredHeldRefShort(held, opts.remote, remoteHeldDefaultBranch(opts)), nil
	}
	primary, primaryRef := choosePrimaryBase(held, maximal)
	changed, _, err := diffTreeDetailedWith(top, primary, sha, runGit)
	if err != nil {
		return nil, "", "", err
	}
	others := make([]string, 0, len(maximal))
	for _, m := range maximal {
		if m != primary {
			others = append(others, m)
		}
	}
	needed, err := filterNeededEntriesWith(top, changed, others, runGit)
	if err != nil {
		return nil, "", "", err
	}
	return needed, primary, primaryRef, nil
}

// defaultBranchNameWith names the remote default branch from the same base resolution the rest of
// coverage uses. A branch working directly on it keeps the default-base answer unchanged.
func defaultBranchNameWith(top string, runGit covGitFunc) string {
	ref, err := resolveBaseWith(top, "", runGit)
	if err != nil {
		return ""
	}
	ref = strings.TrimSpace(ref)
	switch {
	case strings.HasPrefix(ref, "refs/remotes/"):
		rest := strings.TrimPrefix(ref, "refs/remotes/")
		if _, name, ok := strings.Cut(rest, "/"); ok {
			return name
		}
		return rest
	case strings.HasPrefix(ref, "origin/"):
		return strings.TrimPrefix(ref, "origin/")
	default:
		return ref
	}
}

func isDefaultBranchWith(top, branch string, runGit covGitFunc) bool {
	if branch == "" {
		return false
	}
	name := defaultBranchNameWith(top, runGit)
	return name != "" && branch == name
}

// remoteHeldCoverageOptionsWith builds the options for judging a branch by what other branches of
// the remote already hold. The branch's own remote copy is excluded so pushing unchecked work once
// never makes it owe nothing; when no other branch can be read it returns false so callers keep
// today's default-base answer.
func remoteHeldCoverageOptionsWith(top, branch, remote string, runGit covGitFunc) (*coverageOptions, bool) {
	if branch == "" || remote == "" || isDefaultBranchWith(top, branch, runGit) {
		return nil, false
	}
	refs, err := readRemoteTrackingRefsWith(top, remote, runGit)
	if err != nil || len(refs) == 0 {
		return nil, false
	}
	if len(remoteRefsExcept(refs, trackingRefFor(remote, branch))) == 0 {
		return nil, false
	}
	return &coverageOptions{remoteHeld: true, remote: remote, remoteRefs: refs, remoteBranch: branch}, true
}

func remoteHeldCoverageForCommitWith(ctx context.Context, top, branch, commit string, runGit covGitFunc) (*CoverageRecord, bool) {
	opts, ok := remoteHeldCoverageOptionsWith(top, branch, "origin", runGit)
	if !ok {
		return nil, false
	}
	needed, primary, primaryRef, err := remoteHeldNeededWith(ctx, top, commit, opts, runGit)
	if err != nil || primary == "" {
		return nil, false
	}
	return &CoverageRecord{BaseRef: primaryRef, MergeBase: primary, Entries: needed}, true
}

// remoteHeldOwedPathsWith keeps only the changed paths this branch still adds to what other branches
// of origin already hold. It is used by next so merging origin/dev does not ask for a new round over
// code the remote already holds.
func remoteHeldOwedPathsWith(ctx context.Context, top, branch, commitRef string, paths []string, runGit covGitFunc) []string {
	if len(paths) == 0 {
		return paths
	}
	opts, ok := remoteHeldCoverageOptionsWith(top, branch, "origin", runGit)
	if !ok {
		return paths
	}
	needed, primary, _, err := remoteHeldNeededWith(ctx, top, commitRef, opts, runGit)
	if err != nil || primary == "" {
		return paths
	}
	kept := make([]string, 0, len(paths))
	for _, path := range paths {
		if _, ok := needed[path]; ok {
			kept = append(kept, path)
		}
	}
	return kept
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

func dropPathsMatchingCommitWith(top, commit string, curDiff map[string]CoverageEntry, drop map[string]bool, trees treeCache, runGit covGitFunc) error {
	for path, final := range curDiff {
		if drop[path] {
			continue
		}
		commitMode, commitOID, err := trees.lookup(top, commit, path, runGit)
		if err != nil {
			return err
		}
		if commitMode == final.HeadMode && commitOID == final.HeadOID {
			drop[path] = true
		}
	}
	return nil
}

func applyMergedParentWith(ctx context.Context, top, remote, parent string, curDiff map[string]CoverageEntry, drop, held map[string]bool, trees treeCache, runGit covGitFunc) error {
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
	return dropPathsMatchingCommitWith(top, parent, curDiff, drop, trees, runGit)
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
	trees := treeCache{}
	for _, fields := range rows {
		for _, parent := range fields[2:] {
			if err := applyMergedParentWith(ctx, top, remote, parent, curDiff, drop, held, trees, runGit); err != nil {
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
	remoteHeld    bool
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

func remoteHeldDiffPlanWith(ctx context.Context, top, commitRef string, opts *coverageOptions, ans *CoverageAnswer, runGit covGitFunc) (coverageDiffPlan, *coverageOptions, CoverageAnswer, int) {
	needed, primary, primaryRef, buildErr := remoteHeldNeededWith(ctx, top, commitRef, opts, runGit)
	if buildErr != nil && ctx.Err() != nil {
		failAns, code := ans.asUnknown("could not read unpublished commits: "+buildErr.Error(), buildErr.Error())
		return coverageDiffPlan{}, nil, failAns, code
	}
	if buildErr != nil {
		return coverageDiffPlan{}, &coverageOptions{compareNote: fmt.Sprintf("could not compute remote-held commits for %s; compared with default base (git failed: %v)", opts.remote, buildErr)}, CoverageAnswer{}, 0
	}
	plan := coverageDiffPlan{baseRef: primaryRef, mb: primary, curDiff: needed, waiverDiff: needed, remoteHeld: true, remote: opts.remote}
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
	if opts != nil && opts.remoteHeld {
		plan, fallback, failAns, code := remoteHeldDiffPlanWith(ctx, top, commitRef, opts, ans, runGit)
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
