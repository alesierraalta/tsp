package findings

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/alesierraalta/tsp/internal/check"
	"github.com/alesierraalta/tsp/internal/feature"
)

// GitWrapperMarker identifies the POSIX sh git wrapper written by the Pi extension so tsp never
// invokes the wrapper recursively when it shells out to git.
const GitWrapperMarker = "# tsp-git-wrapper-v1"

// Exit codes for PushGuard.
const (
	ExitPushAllow = 0
	ExitPushBlock = 1
	ExitPushError = 2
)

// PushGuardTimeout caps the total wall-clock time a single push-guard decision may spend in git
// subprocesses. Local plumbing reads finish in tens of milliseconds; 10s leaves large headroom
// under load while preventing a hung git process from blocking a session indefinitely.
const PushGuardTimeout = 10 * time.Second

var pushGuardTimeout = PushGuardTimeout

const maxAliasHops = 16

// realGitBin returns the first git executable on PATH whose directory does not hold tsp's git
// wrapper marker, falling back to "git". Go's exec.Command resolves LookPath against the parent
// process PATH (ignoring cmd.Env), so resolving the path explicitly is required to bypass the
// wrapper.
func realGitBin(pathVal string) string {
	for _, d := range filepath.SplitList(pathVal) {
		if d == "" || isTSPWrapperDir(d) {
			continue
		}
		cand := filepath.Join(d, "git")
		info, err := os.Stat(cand)
		if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
			continue
		}
		return cand
	}
	return "git"
}

// envWithoutGitWrapper removes any PATH directory containing tsp's git wrapper marker so tsp's own
// git subprocesses never recurse into or pay for the wrapper.
func envWithoutGitWrapper(env []string) []string {
	idx := -1
	var pathVal string
	for i, kv := range env {
		if strings.HasPrefix(kv, "PATH=") {
			idx = i
			pathVal = kv[len("PATH="):]
			break
		}
	}
	if idx < 0 || pathVal == "" {
		return env
	}
	parts := filepath.SplitList(pathVal)
	filtered := make([]string, 0, len(parts))
	changed := false
	for _, d := range parts {
		if isTSPWrapperDir(d) {
			changed = true
			continue
		}
		filtered = append(filtered, d)
	}
	if !changed {
		return env
	}
	out := make([]string, len(env))
	copy(out, env)
	out[idx] = "PATH=" + strings.Join(filtered, string(os.PathListSeparator))
	return out
}

func envPath(env []string) string {
	for _, kv := range env {
		if strings.HasPrefix(kv, "PATH=") {
			return kv[len("PATH="):]
		}
	}
	return ""
}

func isTSPWrapperDir(dir string) bool {
	if dir == "" {
		return false
	}
	f, err := os.Open(filepath.Join(dir, "git"))
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 64)
	n, _ := f.Read(buf)
	return n > 0 && strings.Contains(string(buf[:n]), GitWrapperMarker)
}

func gitPushExecCtx(ctx context.Context, parsed ParsedGitPush, args ...string) (string, error) {
	prefix := []string{"-C", parsed.Dir}
	if parsed.GitDir != "" {
		prefix = append(prefix, "--git-dir", parsed.GitDir)
	}
	if parsed.WorkTree != "" {
		prefix = append(prefix, "--work-tree", parsed.WorkTree)
	}
	prefix = append(prefix, parsed.ConfigArgs...)
	// Preserve repository env vars (e.g. GIT_DIR, GIT_WORK_TREE) so PushGuard inspects the same
	// repository that git push itself will push. Sibling worktrees use Coverage() (gitCov), which
	// strips repo env vars via RepoFreeEnv.
	env := envWithoutGitWrapper(os.Environ())
	cmd := exec.CommandContext(ctx, realGitBin(envPath(env)), append(prefix, args...)...)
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

func mergeAliasContext(cur, next ParsedGitPush) ParsedGitPush {
	next.Dir = joinGitDir(cur.Dir, next.Dir)
	if next.GitDir == "" {
		next.GitDir = cur.GitDir
	}
	if next.WorkTree == "" {
		next.WorkTree = cur.WorkTree
	}
	next.ConfigArgs = append(append([]string(nil), cur.ConfigArgs...), next.ConfigArgs...)
	return next
}

// resolveAlias follows git alias.<subcmd> chains (including inline -c overrides and shell aliases)
// until it resolves to a push command, a non-push built-in, or an undefined alias.
func resolveAlias(ctx context.Context, parsed ParsedGitPush) (ParsedGitPush, error) {
	visited := map[string]bool{}
	cur := parsed
	for hops := 0; hops < maxAliasHops; hops++ {
		if cur.IsPush {
			return cur, nil
		}
		if cur.Subcmd == "" || isCommonGitBuiltin(cur.Subcmd) {
			return ParsedGitPush{}, nil
		}
		key := strings.ToLower(cur.Subcmd)
		if visited[key] {
			return ParsedGitPush{}, nil
		}
		visited[key] = true

		val, err := gitPushExecCtx(ctx, cur, "config", "--get", "alias."+cur.Subcmd)
		if err != nil {
			if ctx.Err() != nil {
				return ParsedGitPush{}, ctx.Err()
			}
			// Exit 1 means no alias configured for this command.
			return ParsedGitPush{}, nil
		}
		body := strings.TrimRight(val, "\r\n")
		if strings.HasPrefix(body, "!") {
			kind, expanded := parseShellAlias(body, cur.SubcmdArgs)
			switch kind {
			case shellAliasOpaquePush:
				return ParsedGitPush{
					IsPush:     true,
					Dir:        cur.Dir,
					GitDir:     cur.GitDir,
					WorkTree:   cur.WorkTree,
					ConfigArgs: cur.ConfigArgs,
				}, nil
			case shellAliasGit:
				cur = mergeAliasContext(cur, ParseGitPushArgs(expanded))
				continue
			default:
				return ParsedGitPush{}, nil
			}
		}

		tokens, ok := splitGitAliasArgs(body)
		if !ok || len(tokens) == 0 {
			return ParsedGitPush{}, nil
		}
		combined := make([]string, 0, len(tokens)+len(cur.SubcmdArgs))
		combined = append(combined, tokens...)
		combined = append(combined, cur.SubcmdArgs...)
		cur = mergeAliasContext(cur, ParseGitPushArgs(combined))
	}
	return ParsedGitPush{}, nil
}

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

func resolvePushTargetsCtx(ctx context.Context, parsed ParsedGitPush, top string) ([]pushTarget, error) {
	wtBranches, err := readWorktreeBranchesCtx(ctx, parsed)
	if err != nil {
		return nil, err
	}
	headSHA := ""
	if out, err := gitPushExecCtx(ctx, parsed, "rev-parse", "--verify", "--quiet", "HEAD^{commit}"); err == nil {
		headSHA = strings.TrimSpace(out)
	} else if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	headBranch := ""
	if out, err := gitPushExecCtx(ctx, parsed, "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil {
		headBranch = strings.TrimSpace(out)
	} else if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	remote := resolveEffectiveRemote(ctx, parsed, headBranch)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	resolveBranch := func(name, dstBranch string) pushTarget {
		if dstBranch == "" {
			dstBranch = name
		}
		tRef := trackingRefFor(remote, dstBranch)
		branchSHA := ""
		if out, err := gitPushExecCtx(ctx, parsed, "rev-parse", "--verify", "--quiet", "refs/heads/"+name+"^{commit}"); err == nil {
			branchSHA = strings.TrimSpace(out)
		}
		if headBranch != "" && name == headBranch {
			return pushTarget{label: name, dir: top, localSHA: headSHA, trackingRef: tRef, remote: remote, dstBranch: dstBranch}
		}
		if wt, ok := wtBranches[name]; ok {
			return pushTarget{label: name, dir: wt, localSHA: branchSHA, trackingRef: tRef, remote: remote, dstBranch: dstBranch}
		}
		if headSHA != "" && branchSHA == headSHA {
			return pushTarget{label: name, dir: top, localSHA: headSHA, trackingRef: tRef, remote: remote, dstBranch: dstBranch}
		}
		return pushTarget{
			label:       name,
			dir:         top,
			branch:      name,
			commit:      "refs/heads/" + name,
			localSHA:    branchSHA,
			trackingRef: tRef,
			remote:      remote,
			dstBranch:   dstBranch,
		}
	}

	allBranches := func() ([]pushTarget, error) {
		out, err := gitPushExecCtx(ctx, parsed, "for-each-ref", "--format=%(refname:short)", "refs/heads")
		if err != nil {
			return nil, err
		}
		var outTargets []pushTarget
		for _, line := range strings.Split(out, "\n") {
			name := strings.TrimSpace(line)
			if name != "" {
				outTargets = append(outTargets, resolveBranch(name, name))
			}
		}
		return outTargets, nil
	}

	resolveRefspecs := func(refspecs []string) ([]pushTarget, error) {
		var targets []pushTarget
		for i := 0; i < len(refspecs); i++ {
			raw := refspecs[i]
			// Git treats `push <remote> tag <name>` as refs/tags/<name>:refs/tags/<name>.
			if raw == "tag" && i+1 < len(refspecs) {
				i++
				continue
			}
			rs := strings.TrimPrefix(raw, "+")
			src, dst, hasColon := strings.Cut(rs, ":")
			if hasColon && src == "" {
				if dst != "" {
					// Deletion refspec (:dst).
					continue
				}
				// Matching refspec (: or +:) pushes every matching local branch.
				matched, err := allBranches()
				if err != nil {
					return nil, err
				}
				targets = append(targets, matched...)
				continue
			}
			dstIsTagOnly := dst == "" || strings.HasPrefix(dst, "refs/tags/")
			if strings.HasPrefix(src, "refs/tags/") && dstIsTagOnly {
				continue
			}
			dstBranch := ""
			switch {
			case strings.HasPrefix(dst, "refs/heads/"):
				dstBranch = strings.TrimPrefix(dst, "refs/heads/")
			case dst != "" && !strings.HasPrefix(dst, "refs/"):
				dstBranch = dst
			case dst == "":
				dstBranch = headBranch
			}
			if src == "" || src == "HEAD" || src == "@" {
				targets = append(targets, pushTarget{label: "HEAD", dir: top, localSHA: headSHA, trackingRef: trackingRefFor(remote, dstBranch), remote: remote, dstBranch: dstBranch})
				continue
			}
			if strings.HasPrefix(src, "refs/heads/") {
				bName := strings.TrimPrefix(src, "refs/heads/")
				if dst == "" {
					dstBranch = bName
				}
				targets = append(targets, resolveBranch(bName, dstBranch))
				continue
			}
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
				targets = append(targets, resolveBranch(src, dstBranch))
				continue
			}
			if isTagErr == nil && dstIsTagOnly {
				continue
			}
			// Arbitrary revision/commit expression: judge as HEAD if it equals HEAD, or against
			// the destination branch's recorded round when destination is a branch.
			if out, err := gitPushExecCtx(ctx, parsed, "rev-parse", "--verify", "--quiet", src+"^{commit}"); err == nil {
				srcSHA := strings.TrimSpace(out)
				if headSHA != "" && srcSHA == headSHA {
					targets = append(targets, pushTarget{label: src, dir: top, localSHA: srcSHA, trackingRef: trackingRefFor(remote, dstBranch), remote: remote, dstBranch: dstBranch})
					continue
				}
				if dstBranch != "" {
					targets = append(targets, pushTarget{
						label:       src,
						dir:         top,
						branch:      dstBranch,
						commit:      srcSHA,
						localSHA:    srcSHA,
						trackingRef: trackingRefFor(remote, dstBranch),
						remote:      remote,
						dstBranch:   dstBranch,
					})
					continue
				}
			} else if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			targets = append(targets, pushTarget{
				label:      src,
				unknownWhy: fmt.Sprintf("refspec %q is not checked out as HEAD in any worktree", src),
			})
		}
		return targets, nil
	}

	if parsed.All {
		return allBranches()
	}

	if len(parsed.Refspecs) == 0 {
		// Mirror remote pushes all refs.
		if configBool(ctx, parsed, "remote."+remote+".mirror") {
			return allBranches()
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
				return resolveRefspecs(specs)
			}
		} else if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		switch strings.ToLower(configGet(ctx, parsed, "push.default")) {
		case "matching":
			return allBranches()
		case "nothing":
			return nil, nil
		default:
			return []pushTarget{{label: "HEAD", dir: top, localSHA: headSHA, trackingRef: trackingRefFor(remote, headBranch), remote: remote, dstBranch: headBranch}}, nil
		}
	}

	return resolveRefspecs(parsed.Refspecs)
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

func deadlineAnswer(top string) (string, int) {
	reason := fmt.Sprintf("push-guard deadline exceeded (%s)", pushGuardTimeout)
	if top != "" {
		gs, gateErr := check.ResolveGate(top, check.Deps{})
		if gateErr == nil && gs.Decision.Level != "" {
			ans := CoverageAnswer{
				State:      CoverageUnknown,
				Gate:       gs.Decision.Level,
				GateReason: gs.Decision.Reason,
				OptOut:     gs.OptOut,
				Reason:     reason,
			}
			if gs.OptOut && gs.Decision.Level != check.DecisionRequired {
				return "", ExitPushAllow
			}
			if gs.Decision.Level == check.DecisionRequired {
				return formatBlockUnknown(ans, top), ExitPushBlock
			}
			return fmt.Sprintf("tsp: warning — TSP coverage could not be verified (%s)\n", reason), ExitPushAllow
		}
	}
	return fmt.Sprintf("tsp: publish-guard internal error: %s\n", reason), ExitPushError
}

func coverageOptionsForTarget(ctx context.Context, top string, t pushTarget, runGit covGitFunc) (*coverageOptions, error) {
	if t.remote == "" || t.dstBranch == "" {
		return &coverageOptions{compareNote: "remote or destination branch could not be resolved"}, nil
	}
	refs, err := readRemoteTrackingRefsWith(top, t.remote, runGit)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if errors.Is(err, errRemoteNotTrackingName) {
			return &coverageOptions{compareNote: fmt.Sprintf("remote %q is a URL or path, not a remote-tracking name", t.remote)}, nil
		}
		return &coverageOptions{compareNote: fmt.Sprintf("could not read remote-tracking refs for remote %s: %v", t.remote, err)}, nil
	}
	if len(refs) == 0 {
		return &coverageOptions{compareNote: fmt.Sprintf("no remote-tracking refs for remote %s", t.remote)}, nil
	}
	destRef := trackingRefFor(t.remote, t.dstBranch)
	destExists := destinationTrackingRefExists(refs, destRef)
	// A repository working directly on its default branch keeps the default-base answer unchanged.
	if isDefaultBranchWith(top, t.dstBranch, runGit) {
		if destExists {
			return &coverageOptions{remote: t.remote, mergeRemote: t.remote}, nil
		}
		return &coverageOptions{remote: t.remote}, nil
	}
	if len(remoteRefsExcept(refs, destRef)) == 0 {
		// Only this branch's own remote copy exists: keep today's answer rather than calling it covered.
		if destExists {
			return &coverageOptions{remote: t.remote, mergeRemote: t.remote}, nil
		}
		return &coverageOptions{compareNote: fmt.Sprintf("no other remote branches on %s", t.remote)}, nil
	}
	return &coverageOptions{remoteHeld: true, newRemoteBranch: !destExists, remote: t.remote, remoteRefs: refs, remoteBranch: t.dstBranch}, nil
}

// PushGuard decides whether a git invocation may proceed based on tsp findings coverage and the
// repository's gate. It returns the message to write to stderr (empty when silent) and an exit
// code: ExitPushAllow (0), ExitPushBlock (1) or ExitPushError (2).
func PushGuard(args []string) (string, int) {
	ctx, cancel := context.WithTimeout(context.Background(), pushGuardTimeout)
	defer cancel()

	parsed := ParseGitPushArgs(args)
	if !parsed.IsPush {
		if parsed.Subcmd == "" || isCommonGitBuiltin(parsed.Subcmd) {
			return "", ExitPushAllow
		}
		resolved, err := resolveAlias(ctx, parsed)
		if err != nil {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return deadlineAnswer("")
			}
			return fmt.Sprintf("tsp: publish-guard internal error: %v\n", err), ExitPushError
		}
		if !resolved.IsPush {
			return "", ExitPushAllow
		}
		parsed = resolved
	}
	if parsed.Skip {
		return "", ExitPushAllow
	}

	enabled, err := feature.EnabledReadOnly(feature.PublishGuardID)
	if err != nil {
		return fmt.Sprintf("tsp: publish-guard internal error: %v\n", err), ExitPushError
	}
	if !enabled {
		return "", ExitPushAllow
	}

	// If the directory is not a git repository (or cannot be entered), stay silent and let git speak.
	topOut, err := gitPushExecCtx(ctx, parsed, "rev-parse", "--show-toplevel")
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return deadlineAnswer("")
		}
		return "", ExitPushAllow
	}
	top := strings.TrimSpace(topOut)
	if top == "" {
		return "", ExitPushAllow
	}

	targets, err := resolvePushTargetsCtx(ctx, parsed, top)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return deadlineAnswer(top)
		}
		return fmt.Sprintf("tsp: publish-guard internal error: %v\n", err), ExitPushError
	}
	if len(targets) == 0 {
		return "", ExitPushAllow
	}

	var warnFiles []string
	warnSeen := map[string]bool{}
	var warnUnknowns []string
	warnUnknownSeen := map[string]bool{}
	var warnCompares []string
	warnCompareSeen := map[string]bool{}
	addCompare := func(s string) {
		if s != "" && !warnCompareSeen[s] {
			warnCompareSeen[s] = true
			warnCompares = append(warnCompares, s)
		}
	}
	warnDir := top
	usePushExec := parsed.GitDir != "" || parsed.WorkTree != "" || os.Getenv("GIT_DIR") != "" || os.Getenv("GIT_WORK_TREE") != ""

	runPushGit := func(_ string, args ...string) (string, error) {
		return gitPushExecCtx(ctx, parsed, args...)
	}

	for _, t := range targets {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return deadlineAnswer(top)
		}
		var ans CoverageAnswer
		switch {
		case t.unknownWhy != "":
			gs, gateErr := check.ResolveGate(top, check.Deps{})
			ans = CoverageAnswer{
				State:      CoverageUnknown,
				Gate:       gs.Decision.Level,
				GateReason: gs.Decision.Reason,
				OptOut:     gs.OptOut,
				Reason:     t.unknownWhy,
			}
			if gateErr != nil && ans.GateReason == "" {
				ans.GateReason = gateErr.Error()
			}
		default:
			var targetRun covGitFunc
			switch {
			case t.branch != "" && t.commit != "":
				targetRun = runPushGit
			case usePushExec && t.dir == top:
				targetRun = runPushGit
			default:
				targetRun = func(d string, args ...string) (string, error) {
					return gitCovCtx(ctx, d, args...)
				}
			}
			opts, optErr := coverageOptionsForTarget(ctx, top, t, targetRun)
			if optErr != nil {
				if errors.Is(ctx.Err(), context.DeadlineExceeded) {
					return deadlineAnswer(top)
				}
				return fmt.Sprintf("tsp: publish-guard internal error: %v\n", optErr), ExitPushError
			}
			switch {
			case t.branch != "" && t.commit != "":
				ans, _ = coverageForRefOptsCtx(ctx, t.dir, t.branch, t.commit, "", opts, runPushGit)
			case usePushExec && t.dir == top:
				ans, _ = coverageForRefOptsCtx(ctx, t.dir, "", "HEAD", "", opts, runPushGit)
			default:
				ans, _ = coverageForRefOptsCtx(ctx, t.dir, "", "HEAD", "", opts, func(d string, args ...string) (string, error) {
					return gitCovCtx(ctx, d, args...)
				})
			}
		}

		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return deadlineAnswer(top)
		}

		// Fail closed if we already resolved a git repository yet Coverage could not determine its gate.
		if ans.Gate == "" {
			return fmt.Sprintf("tsp: publish-guard internal error: %s\n", strings.TrimSpace(ans.Reason)), ExitPushError
		}

		// Valid waiver or .no-testing-gate on a non-contradicting gate stays silent.
		if ans.Waiver {
			continue
		}
		if ans.OptOut && ans.Gate != check.DecisionRequired {
			continue
		}

		switch ans.State {
		case CoverageCovered, CoverageNothingToCover:
			continue
		case CoverageNotCovered:
			if ans.Gate == check.DecisionRequired {
				return formatBlockNotCovered(ans, targetDir(t, top), staleTrackingNote(ctx, parsed, t)), ExitPushBlock
			}
			warnDir = targetDir(t, top)
			addCompare(ans.comparedWith)
			for _, f := range ans.UncoveredFiles {
				if !warnSeen[f] {
					warnSeen[f] = true
					warnFiles = append(warnFiles, f)
				}
			}
		case CoverageUnknown:
			if ans.Gate == check.DecisionRequired {
				return formatBlockUnknown(ans, targetDir(t, top)), ExitPushBlock
			}
			warnDir = targetDir(t, top)
			addCompare(ans.comparedWith)
			reason := strings.TrimSpace(ans.Reason)
			if reason == "" {
				reason = "coverage could not be determined"
			}
			if !warnUnknownSeen[reason] {
				warnUnknownSeen[reason] = true
				warnUnknowns = append(warnUnknowns, reason)
			}
		}
	}

	compareSuffix := ""
	if len(warnCompares) > 0 {
		compareSuffix = "; compared with " + strings.Join(warnCompares, "; ")
	}
	if len(warnFiles) > 0 && len(warnUnknowns) > 0 {
		return fmt.Sprintf("tsp: warning — production files not covered by TSP (%s) and coverage could not be verified (%s)%s; run `%s` after TSP\n",
			quotePaths(warnFiles), strings.Join(warnUnknowns, "; "), compareSuffix, recordCommand(warnDir)), ExitPushAllow
	}
	if len(warnFiles) > 0 {
		return fmt.Sprintf("tsp: warning — production files not covered by TSP (%s)%s; run `%s` after TSP\n",
			quotePaths(warnFiles), compareSuffix, recordCommand(warnDir)), ExitPushAllow
	}
	if len(warnUnknowns) > 0 {
		return fmt.Sprintf("tsp: warning — TSP coverage could not be verified (%s)%s; run `%s` after TSP\n",
			strings.Join(warnUnknowns, "; "), compareSuffix, recordCommand(warnDir)), ExitPushAllow
	}
	return "", ExitPushAllow
}

func targetDir(t pushTarget, fallback string) string {
	if t.dir != "" {
		return t.dir
	}
	return fallback
}

func waiverInstruction(base string) string {
	if base != "" {
		return fmt.Sprintf("Only the user can waive this, by running `tsp check --base %s --no-test-needed \"<reason>\"` and committing `%s`.", shellQuote(base), check.WaiverName)
	}
	return fmt.Sprintf("Only the user can waive this, by running `tsp check --base <ref> --no-test-needed \"<reason>\"` and committing `%s`.", check.WaiverName)
}

func formatBlockNotCovered(ans CoverageAnswer, dir, staleNote string) string {
	what := quotePaths(ans.UncoveredFiles)
	scope := "Not covered: " + what
	if ans.Round > 0 {
		scope = fmt.Sprintf("Not covered (since round %d): %s", ans.Round, what)
	} else if ans.Branch != "" {
		scope = fmt.Sprintf("Not covered (no TSP round recorded for branch %s): %s", ans.Branch, what)
	}
	lines := []string{
		"tsp: push blocked — production files are not covered by a TSP run.",
		scope,
	}
	if ans.comparedWith != "" {
		lines = append(lines, "Compared with: "+ans.comparedWith)
	}
	if staleNote != "" {
		lines = append(lines, staleNote)
	}
	lines = append(lines,
		"Why it matters: this repository requires TSP coverage before publishing, so changed code does not ship without defect witnesses.",
		fmt.Sprintf("Next: run TSP on this branch, commit the changes, then run `%s`", recordCommand(dir)),
		waiverInstruction(ans.Base),
	)
	return strings.Join(lines, "\n") + "\n"
}

func formatBlockUnknown(ans CoverageAnswer, dir string) string {
	reason := strings.TrimSpace(ans.Reason)
	if reason == "" {
		reason = "coverage could not be determined"
	}
	next := fmt.Sprintf("fix the issue above, then run `tsp findings coverage --cwd %s`", shellQuote(dir))
	lower := strings.ToLower(reason)
	switch {
	case strings.Contains(lower, "detached head") || strings.Contains(lower, "no stored coverage") || strings.Contains(lower, "partial scope"):
		next = fmt.Sprintf("switch to a branch (if detached), run TSP, commit the changes, then run `%s`", recordCommand(dir))
	case strings.Contains(lower, "no base branch") || strings.Contains(lower, "no common ancestor"):
		next = fmt.Sprintf("pass the base branch with `%s`", coverageCommand(dir))
	}
	lines := []string{
		"tsp: push blocked — TSP coverage could not be verified.",
		"Reason: " + reason,
	}
	if ans.comparedWith != "" {
		lines = append(lines, "Compared with: "+ans.comparedWith)
	}
	lines = append(lines,
		"Why it matters: this repository requires TSP coverage before publishing, and an unverified state cannot be assumed covered.",
		"Next: "+next,
		waiverInstruction(ans.Base),
	)
	return strings.Join(lines, "\n") + "\n"
}
