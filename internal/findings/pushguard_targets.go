package findings

import (
	"context"
	"fmt"
	"strings"
)

type worktreeBranchMap map[string]string // branch name (without refs/heads/) -> worktree path

func readWorktreeBranchesCtx(ctx context.Context, parsed ParsedGitPush) (worktreeBranchMap, error) {
	out, err := gitPushExecCtx(ctx, parsed, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	m := worktreeBranchMap{}
	var wtPath, wtBranch string
	prunable := false
	flush := func() {
		if wtPath != "" && wtBranch != "" && !prunable {
			m[wtBranch] = wtPath
		}
		wtPath, wtBranch, prunable = "", "", false
	}
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.TrimSpace(line) == "":
			flush()
		case strings.HasPrefix(line, "worktree "):
			wtPath = strings.TrimSpace(strings.TrimPrefix(line, "worktree "))
		case strings.HasPrefix(line, "branch refs/heads/"):
			wtBranch = strings.TrimSpace(strings.TrimPrefix(line, "branch refs/heads/"))
		case strings.HasPrefix(line, "prunable"):
			prunable = true
		}
	}
	flush()
	return m, nil
}

type pushTarget struct {
	label       string
	dir         string // worktree dir (for HEAD) or top dir (for branch+commit)
	branch      string // non-empty when judging a non-HEAD commit against this branch's round
	commit      string // non-empty commit ref/sha to judge when branch is set
	localSHA    string // resolved local commit SHA for staleness note comparison
	trackingRef string // refs/remotes/<remote>/<branch> when known
	remote      string // effective remote name or URL
	dstBranch   string // destination branch on that remote
	unknownWhy  string // non-empty when target cannot be judged against any worktree or round
}

func configBool(ctx context.Context, parsed ParsedGitPush, key string) bool {
	out, err := gitPushExecCtx(ctx, parsed, "config", "--bool", "--get", key)
	if err != nil {
		return false
	}
	return strings.TrimSpace(out) == "true"
}

func configGet(ctx context.Context, parsed ParsedGitPush, key string) string {
	out, err := gitPushExecCtx(ctx, parsed, "config", "--get", key)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

func resolveEffectiveRemote(ctx context.Context, parsed ParsedGitPush, headBranch string) string {
	if parsed.Remote != "" {
		return parsed.Remote
	}
	if headBranch != "" {
		if r := configGet(ctx, parsed, "branch."+headBranch+".pushRemote"); r != "" {
			return r
		}
	}
	if r := configGet(ctx, parsed, "remote.pushDefault"); r != "" {
		return r
	}
	if headBranch != "" {
		if r := configGet(ctx, parsed, "branch."+headBranch+".remote"); r != "" {
			return r
		}
	}
	return "origin"
}

func trackingRefFor(remote, branch string) string {
	if remote == "" || branch == "" || strings.Contains(remote, "/") || strings.Contains(remote, ":") {
		return ""
	}
	return "refs/remotes/" + remote + "/" + branch
}

// targetResolver is what the questions about one push's targets share.
type targetResolver struct {
	ctx        context.Context
	parsed     ParsedGitPush
	top        string
	wtBranches worktreeBranchMap
	headSHA    string // empty on an unborn HEAD
	headBranch string // empty on a detached HEAD
	remote     string // the remote this push goes to
}

func resolvePushTargetsCtx(ctx context.Context, parsed ParsedGitPush, top string) ([]pushTarget, error) {
	wtBranches, err := readWorktreeBranchesCtx(ctx, parsed)
	if err != nil {
		return nil, err
	}
	tr := &targetResolver{ctx: ctx, parsed: parsed, top: top, wtBranches: wtBranches}
	if err := tr.readHead(); err != nil {
		return nil, err
	}
	if parsed.All {
		return tr.allBranches()
	}
	if len(parsed.Refspecs) == 0 {
		return tr.implicitTargets()
	}
	return tr.refspecTargets(parsed.Refspecs)
}

// readHead reads what is checked out and which remote it pushes to.
func (tr *targetResolver) readHead() error {
	ctx, parsed := tr.ctx, tr.parsed
	if out, err := gitPushExecCtx(ctx, parsed, "rev-parse", "--verify", "--quiet", "HEAD^{commit}"); err == nil {
		tr.headSHA = strings.TrimSpace(out)
	} else if ctx.Err() != nil {
		return ctx.Err()
	}
	if out, err := gitPushExecCtx(ctx, parsed, "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil {
		tr.headBranch = strings.TrimSpace(out)
	} else if ctx.Err() != nil {
		return ctx.Err()
	}
	tr.remote = resolveEffectiveRemote(ctx, parsed, tr.headBranch)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return nil
}

// branchTarget says where the local branch name, pushed to dstBranch, is judged.
func (tr *targetResolver) branchTarget(name, dstBranch string) pushTarget {
	if dstBranch == "" {
		dstBranch = name
	}
	tRef := trackingRefFor(tr.remote, dstBranch)
	branchSHA := ""
	if out, err := gitPushExecCtx(tr.ctx, tr.parsed, "rev-parse", "--verify", "--quiet", "refs/heads/"+name+"^{commit}"); err == nil {
		branchSHA = strings.TrimSpace(out)
	}
	if tr.headBranch != "" && name == tr.headBranch {
		return pushTarget{label: name, dir: tr.top, localSHA: tr.headSHA, trackingRef: tRef, remote: tr.remote, dstBranch: dstBranch}
	}
	if wt, ok := tr.wtBranches[name]; ok {
		return pushTarget{label: name, dir: wt, localSHA: branchSHA, trackingRef: tRef, remote: tr.remote, dstBranch: dstBranch}
	}
	if tr.headSHA != "" && branchSHA == tr.headSHA {
		return pushTarget{label: name, dir: tr.top, localSHA: tr.headSHA, trackingRef: tRef, remote: tr.remote, dstBranch: dstBranch}
	}
	return pushTarget{
		label:       name,
		dir:         tr.top,
		branch:      name,
		commit:      "refs/heads/" + name,
		localSHA:    branchSHA,
		trackingRef: tRef,
		remote:      tr.remote,
		dstBranch:   dstBranch,
	}
}

func (tr *targetResolver) allBranches() ([]pushTarget, error) {
	out, err := gitPushExecCtx(tr.ctx, tr.parsed, "for-each-ref", "--format=%(refname:short)", "refs/heads")
	if err != nil {
		return nil, err
	}
	var outTargets []pushTarget
	for _, line := range strings.Split(out, "\n") {
		name := strings.TrimSpace(line)
		if name != "" {
			outTargets = append(outTargets, tr.branchTarget(name, name))
		}
	}
	return outTargets, nil
}

// implicitTargets answers a push that names no refspec, from the repository's configuration.
func (tr *targetResolver) implicitTargets() ([]pushTarget, error) {
	ctx, parsed, remote := tr.ctx, tr.parsed, tr.remote
	// Mirror remote pushes all refs.
	if configBool(ctx, parsed, "remote."+remote+".mirror") {
		return tr.allBranches()
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	// Configured remote.<remote>.push refspecs override push.default.
	if out, err := gitPushExecCtx(ctx, parsed, "config", "--get-all", "remote."+remote+".push"); err == nil {
		var specs []string
		for _, line := range strings.Split(out, "\n") {
			if s := strings.TrimSpace(line); s != "" {
				specs = append(specs, s)
			}
		}
		if len(specs) > 0 {
			return tr.refspecTargets(specs)
		}
	} else if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	switch strings.ToLower(configGet(ctx, parsed, "push.default")) {
	case "matching":
		return tr.allBranches()
	case "nothing":
		return nil, nil
	default:
		return []pushTarget{{label: "HEAD", dir: tr.top, localSHA: tr.headSHA, trackingRef: trackingRefFor(remote, tr.headBranch), remote: remote, dstBranch: tr.headBranch}}, nil
	}
}

func (tr *targetResolver) refspecTargets(refspecs []string) ([]pushTarget, error) {
	var targets []pushTarget
	for i := 0; i < len(refspecs); i++ {
		raw := refspecs[i]
		// Git treats `push <remote> tag <name>` as refs/tags/<name>:refs/tags/<name>.
		if raw == "tag" && i+1 < len(refspecs) {
			i++
			continue
		}
		found, err := tr.oneRefspec(raw)
		if err != nil {
			return nil, err
		}
		targets = append(targets, found...)
	}
	return targets, nil
}

// oneRefspec lists what one refspec publishes: no target for a deletion or a tag.
func (tr *targetResolver) oneRefspec(raw string) ([]pushTarget, error) {
	rs := strings.TrimPrefix(raw, "+")
	src, dst, hasColon := strings.Cut(rs, ":")
	if hasColon && src == "" {
		if dst != "" {
			// Deletion refspec (:dst).
			return nil, nil
		}
		// Matching refspec (: or +:) pushes every matching local branch.
		return tr.allBranches()
	}
	dstIsTagOnly := dst == "" || strings.HasPrefix(dst, "refs/tags/")
	if strings.HasPrefix(src, "refs/tags/") && dstIsTagOnly {
		return nil, nil
	}
	dstBranch := ""
	switch {
	case strings.HasPrefix(dst, "refs/heads/"):
		dstBranch = strings.TrimPrefix(dst, "refs/heads/")
	case dst != "" && !strings.HasPrefix(dst, "refs/"):
		dstBranch = dst
	case dst == "":
		dstBranch = tr.headBranch
	}
	if src == "" || src == "HEAD" || src == "@" {
		return []pushTarget{{label: "HEAD", dir: tr.top, localSHA: tr.headSHA, trackingRef: trackingRefFor(tr.remote, dstBranch), remote: tr.remote, dstBranch: dstBranch}}, nil
	}
	if strings.HasPrefix(src, "refs/heads/") {
		bName := strings.TrimPrefix(src, "refs/heads/")
		if dst == "" {
			dstBranch = bName
		}
		return []pushTarget{tr.branchTarget(bName, dstBranch)}, nil
	}
	return tr.shortNameTargets(src, dst, dstBranch, dstIsTagOnly)
}

// shortNameTargets answers a source that may be a branch, a tag or any revision.
func (tr *targetResolver) shortNameTargets(src, dst, dstBranch string, dstIsTagOnly bool) ([]pushTarget, error) {
	ctx, parsed := tr.ctx, tr.parsed
	// Check if it names a local branch or tag.
	_, isBranchErr := gitPushExecCtx(ctx, parsed, "show-ref", "--verify", "--quiet", "refs/heads/"+src)
	_, isTagErr := gitPushExecCtx(ctx, parsed, "show-ref", "--verify", "--quiet", "refs/tags/"+src)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if isBranchErr == nil {
		if dst == "" {
			dstBranch = src
		}
		return []pushTarget{tr.branchTarget(src, dstBranch)}, nil
	}
	if isTagErr == nil && dstIsTagOnly {
		return nil, nil
	}
	return tr.revisionTargets(src, dstBranch)
}

// revisionTargets judges an arbitrary revision as HEAD if it equals HEAD, or against the destination branch's
// recorded round when destination is a branch.
func (tr *targetResolver) revisionTargets(src, dstBranch string) ([]pushTarget, error) {
	ctx, remote := tr.ctx, tr.remote
	if out, err := gitPushExecCtx(ctx, tr.parsed, "rev-parse", "--verify", "--quiet", src+"^{commit}"); err == nil {
		srcSHA := strings.TrimSpace(out)
		if tr.headSHA != "" && srcSHA == tr.headSHA {
			return []pushTarget{{label: src, dir: tr.top, localSHA: srcSHA, trackingRef: trackingRefFor(remote, dstBranch), remote: remote, dstBranch: dstBranch}}, nil
		}
		if dstBranch != "" {
			return []pushTarget{{
				label:       src,
				dir:         tr.top,
				branch:      dstBranch,
				commit:      srcSHA,
				localSHA:    srcSHA,
				trackingRef: trackingRefFor(remote, dstBranch),
				remote:      remote,
				dstBranch:   dstBranch,
			}}, nil
		}
	} else if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return []pushTarget{{
		label:      src,
		unknownWhy: fmt.Sprintf("refspec %q is not checked out as HEAD in any worktree", src),
	}}, nil
}

func staleTrackingNote(ctx context.Context, parsed ParsedGitPush, t pushTarget) string {
	if t.trackingRef == "" || t.localSHA == "" {
		return ""
	}
	out, err := gitPushExecCtx(ctx, parsed, "rev-parse", "--verify", "--quiet", t.trackingRef+"^{commit}")
	if err != nil {
		return ""
	}
	if strings.TrimSpace(out) != t.localSHA {
		return ""
	}
	short := t.localSHA
	if len(short) > 8 {
		short = short[:8]
	}
	return fmt.Sprintf("Note: local tracking ref %s already points to %s, but it may be stale (the remote ref may have been deleted or moved).", t.trackingRef, short)
}
