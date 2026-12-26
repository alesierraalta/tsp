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

// guardExit is an answer PushGuard gives at once; nil means go on asking.
type guardExit struct {
	message string
	code    int
}

// PushGuard decides whether a git invocation may proceed based on tsp findings coverage and the
// repository's gate. It returns the message to write to stderr (empty when silent) and an exit
// code: ExitPushAllow (0), ExitPushBlock (1) or ExitPushError (2).
func PushGuard(args []string) (string, int) {
	ctx, cancel := context.WithTimeout(context.Background(), pushGuardTimeout)
	defer cancel()

	parsed, exit := pushCommand(ctx, args)
	if exit != nil {
		return exit.message, exit.code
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

	parsed = withOwnWorkTree(ctx, parsed)
	top, exit := pushRepository(ctx, parsed)
	if exit != nil {
		return exit.message, exit.code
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

	judge := newPushJudge(ctx, parsed, top)
	for _, t := range targets {
		ans, exit := judge.coverage(t)
		if exit != nil {
			return exit.message, exit.code
		}
		// Fail closed if we already resolved a git repository yet Coverage could not determine its gate.
		if ans.Gate == "" {
			return fmt.Sprintf("tsp: publish-guard internal error: %s\n", strings.TrimSpace(ans.Reason)), ExitPushError
		}
		if waived(ans) {
			continue
		}
		if block := judge.blockOrWarn(t, ans); block != "" {
			return block, ExitPushBlock
		}
	}
	return judge.warnings.message(), ExitPushAllow
}

// pushCommand reads args as a push, following aliases; anything else exits.
func pushCommand(ctx context.Context, args []string) (ParsedGitPush, *guardExit) {
	parsed := ParseGitPushArgs(args)
	if parsed.IsPush {
		return parsed, nil
	}
	if parsed.Subcmd == "" || isCommonGitBuiltin(parsed.Subcmd) {
		return parsed, &guardExit{"", ExitPushAllow}
	}
	resolved, err := resolveAlias(ctx, parsed)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			message, code := deadlineAnswer("")
			return parsed, &guardExit{message, code}
		}
		return parsed, &guardExit{fmt.Sprintf("tsp: publish-guard internal error: %v\n", err), ExitPushError}
	}
	if !resolved.IsPush {
		return parsed, &guardExit{"", ExitPushAllow}
	}
	return resolved, nil
}

// withOwnWorkTree names the work tree of a push that gives only its git directory. Git would take the current
// directory for it, and the guard would read .tsp.json and the changed files there instead of in the repository.
func withOwnWorkTree(ctx context.Context, parsed ParsedGitPush) ParsedGitPush {
	onlyGitDir := parsed.GitDir != "" || os.Getenv("GIT_DIR") != ""
	if !onlyGitDir || parsed.WorkTree != "" || os.Getenv("GIT_WORK_TREE") != "" {
		return parsed
	}
	if configured, err := gitPushExecCtx(ctx, parsed, "config", "core.worktree"); err == nil && strings.TrimSpace(configured) != "" {
		return parsed // a submodule: git already knows its work tree
	}
	out, err := gitPushExecCtx(ctx, parsed, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return parsed
	}
	gitDir := strings.TrimSpace(out)
	// Run inside the repository, its own root answers, even when the git directory is kept somewhere else.
	if here, err := gitCovCtx(ctx, parsed.Dir, "rev-parse", "--absolute-git-dir"); err == nil && strings.TrimSpace(here) == gitDir {
		if top, err := gitCovCtx(ctx, parsed.Dir, "rev-parse", "--show-toplevel"); err == nil {
			parsed.WorkTree = strings.TrimSpace(top)
			return parsed
		}
	}
	// A linked worktree's git directory says where its .git file is.
	if link, err := os.ReadFile(filepath.Join(gitDir, "gitdir")); err == nil {
		dotGit := strings.TrimSpace(string(link))
		if !filepath.IsAbs(dotGit) {
			dotGit = filepath.Join(gitDir, dotGit)
		}
		parsed.WorkTree = filepath.Dir(dotGit)
		return parsed
	}
	bare, err := gitPushExecCtx(ctx, parsed, "config", "--type=bool", "core.bare")
	if filepath.Base(gitDir) != ".git" || (err == nil && strings.TrimSpace(bare) == "true") {
		return parsed
	}
	parsed.WorkTree = filepath.Dir(gitDir)
	return parsed
}

// pushRepository is the root of the repository the push comes from.
func pushRepository(ctx context.Context, parsed ParsedGitPush) (string, *guardExit) {
	// If the directory is not a git repository (or cannot be entered), stay silent and let git speak.
	topOut, err := gitPushExecCtx(ctx, parsed, "rev-parse", "--show-toplevel")
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			message, code := deadlineAnswer("")
			return "", &guardExit{message, code}
		}
		return "", &guardExit{"", ExitPushAllow}
	}
	top := strings.TrimSpace(topOut)
	if top == "" {
		return "", &guardExit{"", ExitPushAllow}
	}
	return top, nil
}

// pushJudge is what judging each target of one push shares.
type pushJudge struct {
	ctx         context.Context
	parsed      ParsedGitPush
	top         string
	usePushExec bool // the push names its repository by --git-dir, --work-tree or the environment
	warnings    pushWarnings
}

func newPushJudge(ctx context.Context, parsed ParsedGitPush, top string) *pushJudge {
	return &pushJudge{
		ctx:         ctx,
		parsed:      parsed,
		top:         top,
		usePushExec: parsed.GitDir != "" || parsed.WorkTree != "" || os.Getenv("GIT_DIR") != "" || os.Getenv("GIT_WORK_TREE") != "",
		warnings:    pushWarnings{dir: top, seenFile: map[string]bool{}, seenUnknown: map[string]bool{}, seenCompare: map[string]bool{}},
	}
}

// pushGit runs git as the push itself would see the repository.
func (j *pushJudge) pushGit(_ string, args ...string) (string, error) {
	return gitPushExecCtx(j.ctx, j.parsed, args...)
}

// worktreeGit runs git in a worktree, free of the repository environment.
func (j *pushJudge) worktreeGit(d string, args ...string) (string, error) {
	return gitCovCtx(j.ctx, d, args...)
}

// coverage answers whether the target's change is covered; a passed deadline or an internal error exits.
func (j *pushJudge) coverage(t pushTarget) (CoverageAnswer, *guardExit) {
	if errors.Is(j.ctx.Err(), context.DeadlineExceeded) {
		return j.deadline()
	}
	var ans CoverageAnswer
	switch {
	case t.unknownWhy != "":
		ans = unresolvedAnswer(j.top, t.unknownWhy)
	default:
		var targetRun covGitFunc
		switch {
		case t.branch != "" && t.commit != "":
			targetRun = j.pushGit
		case j.usePushExec && t.dir == j.top:
			targetRun = j.pushGit
		default:
			targetRun = j.worktreeGit
		}
		opts, optErr := coverageOptionsForTarget(j.ctx, j.top, t, targetRun)
		if optErr != nil {
			if errors.Is(j.ctx.Err(), context.DeadlineExceeded) {
				return j.deadline()
			}
			return CoverageAnswer{}, &guardExit{fmt.Sprintf("tsp: publish-guard internal error: %v\n", optErr), ExitPushError}
		}
		switch {
		case t.branch != "" && t.commit != "":
			ans, _ = coverageForRefOptsCtx(j.ctx, t.dir, t.branch, t.commit, "", opts, j.pushGit)
		case j.usePushExec && t.dir == j.top:
			ans, _ = coverageForRefOptsCtx(j.ctx, t.dir, "", "HEAD", "", opts, j.pushGit)
		default:
			ans, _ = coverageForRefOptsCtx(j.ctx, t.dir, "", "HEAD", "", opts, j.worktreeGit)
		}
	}

	if errors.Is(j.ctx.Err(), context.DeadlineExceeded) {
		return j.deadline()
	}
	return ans, nil
}

func (j *pushJudge) deadline() (CoverageAnswer, *guardExit) {
	message, code := deadlineAnswer(j.top)
	return CoverageAnswer{}, &guardExit{message, code}
}

// unresolvedAnswer is the answer for a target no worktree or round can judge: unknown, under the repository's gate.
func unresolvedAnswer(top, why string) CoverageAnswer {
	gs, gateErr := check.ResolveGate(top, check.Deps{})
	ans := CoverageAnswer{
		State:      CoverageUnknown,
		Gate:       gs.Decision.Level,
		GateReason: gs.Decision.Reason,
		OptOut:     gs.OptOut,
		Reason:     why,
	}
	if gateErr != nil && ans.GateReason == "" {
		ans.GateReason = gateErr.Error()
	}
	return ans
}

// waived reports a valid waiver, or .no-testing-gate on a non-contradicting gate: both stay silent.
func waived(ans CoverageAnswer) bool {
	if ans.Waiver {
		return true
	}
	return ans.OptOut && ans.Gate != check.DecisionRequired
}

// blockOrWarn returns the message that blocks the push for this target, or keeps what to warn about.
func (j *pushJudge) blockOrWarn(t pushTarget, ans CoverageAnswer) string {
	switch ans.State {
	case CoverageCovered, CoverageNothingToCover:
	case CoverageNotCovered:
		if ans.Gate == check.DecisionRequired {
			return formatBlockNotCovered(ans, targetDir(t, j.top), staleTrackingNote(j.ctx, j.parsed, t))
		}
		j.warnings.notCovered(targetDir(t, j.top), ans)
	case CoverageUnknown:
		if ans.Gate == check.DecisionRequired {
			return formatBlockUnknown(ans, targetDir(t, j.top))
		}
		j.warnings.unverified(targetDir(t, j.top), ans)
	}
	return ""
}

// pushWarnings gathers, without repeats, what a push that is allowed still has to say.
type pushWarnings struct {
	dir                                string   // where the suggested record runs: the last target warned about
	files, unknowns, compares          []string // uncovered files, reasons coverage is unknown, what was compared with
	seenFile, seenUnknown, seenCompare map[string]bool
}

func (w *pushWarnings) compared(dir, with string) {
	w.dir = dir
	if with != "" && !w.seenCompare[with] {
		w.seenCompare[with] = true
		w.compares = append(w.compares, with)
	}
}

func (w *pushWarnings) notCovered(dir string, ans CoverageAnswer) {
	w.compared(dir, ans.comparedWith)
	for _, f := range ans.UncoveredFiles {
		if !w.seenFile[f] {
			w.seenFile[f] = true
			w.files = append(w.files, f)
		}
	}
}

func (w *pushWarnings) unverified(dir string, ans CoverageAnswer) {
	w.compared(dir, ans.comparedWith)
	reason := strings.TrimSpace(ans.Reason)
	if reason == "" {
		reason = "coverage could not be determined"
	}
	if !w.seenUnknown[reason] {
		w.seenUnknown[reason] = true
		w.unknowns = append(w.unknowns, reason)
	}
}

// message is the warning to print, empty when there is none.
func (w *pushWarnings) message() string {
	compareSuffix := ""
	if len(w.compares) > 0 {
		compareSuffix = "; compared with " + strings.Join(w.compares, "; ")
	}
	if len(w.files) > 0 && len(w.unknowns) > 0 {
		return fmt.Sprintf("tsp: warning — production files not covered by TSP (%s) and coverage could not be verified (%s)%s; run `%s` after TSP\n",
			quotePaths(w.files), strings.Join(w.unknowns, "; "), compareSuffix, recordCommand(w.dir))
	}
	if len(w.files) > 0 {
		return fmt.Sprintf("tsp: warning — production files not covered by TSP (%s)%s; run `%s` after TSP\n",
			quotePaths(w.files), compareSuffix, recordCommand(w.dir))
	}
	if len(w.unknowns) > 0 {
		return fmt.Sprintf("tsp: warning — TSP coverage could not be verified (%s)%s; run `%s` after TSP\n",
			strings.Join(w.unknowns, "; "), compareSuffix, recordCommand(w.dir))
	}
	return ""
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
