package findings

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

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

// ParsedGitPush is what ParseGitPushArgs extracts from a raw git invocation's argv.
type ParsedGitPush struct {
	IsPush   bool
	Dir      string
	GitDir   string
	WorkTree string
	Skip     bool // delete-only, tags-only, dry-run or help
	All      bool // --all, --branches or --mirror
	Refspecs []string
}

var gitGlobalValueFlags = map[string]bool{
	"-C":             true,
	"-c":             true,
	"--git-dir":      true,
	"--work-tree":    true,
	"--namespace":    true,
	"--config-env":   true,
	"--attr-source":  true,
	"--super-prefix": true,
}

var gitGlobalInfoFlags = map[string]bool{
	"-v":          true,
	"--version":   true,
	"-h":          true,
	"--help":      true,
	"--html-path": true,
	"--man-path":  true,
	"--info-path": true,
}

var pushValueFlags = map[string]bool{
	"--repo":         true,
	"--receive-pack": true,
	"--exec":         true,
	"--upload-pack":  true,
	"--push-option":  true,
	"-o":             true,
}

// ParseGitPushArgs parses git's global options and, when the subcommand is push, parses push flags
// and refspecs without calling git.
func ParseGitPushArgs(args []string) ParsedGitPush {
	dir := "."
	var gitDir, workTree string
	i := 0
	for i < len(args) {
		a := args[i]
		if a == "--" {
			i++
			break
		}
		if a == "-" || !strings.HasPrefix(a, "-") {
			break
		}
		if strings.HasPrefix(a, "--") {
			name, val, hasEq := strings.Cut(a, "=")
			if gitGlobalInfoFlags[name] {
				return ParsedGitPush{}
			}
			if name == "--exec-path" && !hasEq {
				return ParsedGitPush{}
			}
			if gitGlobalValueFlags[name] {
				if !hasEq {
					if i+1 >= len(args) {
						return ParsedGitPush{}
					}
					i++
					val = args[i]
				}
				switch name {
				case "--git-dir":
					gitDir = val
				case "--work-tree":
					workTree = val
				}
			}
			i++
			continue
		}
		// Short option cluster (e.g. -C dir, -Cdir, -pC dir, -c k=v, -h, -v).
		cluster := a[1:]
		for j := 0; j < len(cluster); j++ {
			ch := cluster[j]
			if ch == 'h' || ch == 'v' {
				return ParsedGitPush{}
			}
			if ch == 'C' || ch == 'c' {
				var val string
				if j+1 < len(cluster) {
					val = cluster[j+1:]
				} else {
					if i+1 >= len(args) {
						return ParsedGitPush{}
					}
					i++
					val = args[i]
				}
				if ch == 'C' {
					dir = joinGitDir(dir, val)
				}
				break
			}
		}
		i++
	}
	if i >= len(args) || args[i] != "push" {
		return ParsedGitPush{}
	}
	return parsePushSubcommand(args[i+1:], dir, gitDir, workTree)
}

func joinGitDir(base, next string) string {
	if next == "" {
		return base
	}
	if filepath.IsAbs(next) {
		return filepath.Clean(next)
	}
	if base == "" || base == "." {
		return filepath.Clean(next)
	}
	return filepath.Clean(filepath.Join(base, next))
}

func parsePushSubcommand(args []string, dir, gitDir, workTree string) ParsedGitPush {
	parsed := ParsedGitPush{
		IsPush:   true,
		Dir:      dir,
		GitDir:   gitDir,
		WorkTree: workTree,
	}
	var all, tags, del, dryRun, help, hasRepo bool
	var pos []string
	afterDoubleDash := false

	for i := 0; i < len(args); i++ {
		a := args[i]
		if afterDoubleDash {
			pos = append(pos, a)
			continue
		}
		if a == "--" {
			afterDoubleDash = true
			continue
		}
		if a == "-" || !strings.HasPrefix(a, "-") {
			pos = append(pos, a)
			continue
		}
		if strings.HasPrefix(a, "--") {
			name, _, hasEq := strings.Cut(a, "=")
			switch name {
			case "--all", "--branches", "--mirror":
				all = true
			case "--no-all", "--no-branches", "--no-mirror":
				all = false
			case "--tags":
				tags = true
			case "--no-tags":
				tags = false
			case "--delete":
				del = true
			case "--no-delete":
				del = false
			case "--dry-run":
				dryRun = true
			case "--no-dry-run":
				dryRun = false
			case "--help":
				help = true
			case "--repo":
				hasRepo = true
				if !hasEq && i+1 < len(args) {
					i++
				}
			default:
				if pushValueFlags[name] && !hasEq && i+1 < len(args) {
					i++
				}
			}
			continue
		}
		cluster := a[1:]
		for j := 0; j < len(cluster); j++ {
			switch cluster[j] {
			case 'd':
				del = true
			case 'n':
				dryRun = true
			case 'h':
				help = true
			case 'o':
				if j+1 >= len(cluster) && i+1 < len(args) {
					i++
				}
				j = len(cluster) // rest of cluster is the -o value
			}
		}
	}

	if hasRepo && len(pos) == 1 {
		parsed.Refspecs = pos
	} else if len(pos) > 1 {
		parsed.Refspecs = pos[1:]
	}
	parsed.All = all
	if help || dryRun || del || (tags && !all && len(parsed.Refspecs) == 0) {
		parsed.Skip = true
	}
	return parsed
}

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

func gitPushExec(parsed ParsedGitPush, args ...string) (string, error) {
	prefix := []string{"-C", parsed.Dir}
	if parsed.GitDir != "" {
		prefix = append(prefix, "--git-dir", parsed.GitDir)
	}
	if parsed.WorkTree != "" {
		prefix = append(prefix, "--work-tree", parsed.WorkTree)
	}
	// Preserve repository env vars (e.g. GIT_DIR, GIT_WORK_TREE) so PushGuard inspects the same
	// repository that git push itself will push. Sibling worktrees use Coverage() (gitCov), which
	// strips repo env vars via RepoFreeEnv.
	env := envWithoutGitWrapper(os.Environ())
	cmd := exec.Command(realGitBin(envPath(env)), append(prefix, args...)...)
	cmd.Env = env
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

type worktreeBranchMap map[string]string // branch name (without refs/heads/) -> worktree path

func readWorktreeBranches(parsed ParsedGitPush) (worktreeBranchMap, error) {
	out, err := gitPushExec(parsed, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	m := worktreeBranchMap{}
	var wtPath string
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "worktree ") {
			wtPath = strings.TrimSpace(strings.TrimPrefix(line, "worktree "))
		} else if strings.HasPrefix(line, "branch refs/heads/") && wtPath != "" {
			branch := strings.TrimSpace(strings.TrimPrefix(line, "branch refs/heads/"))
			m[branch] = wtPath
		}
	}
	return m, nil
}

type pushTarget struct {
	label      string
	dir        string // non-empty when we should ask Coverage(dir, "")
	unknownWhy string // non-empty when target cannot be judged against any worktree HEAD
}

func resolvePushTargets(parsed ParsedGitPush, top string) ([]pushTarget, error) {
	wtBranches, err := readWorktreeBranches(parsed)
	if err != nil {
		return nil, err
	}
	headSHA := ""
	if out, err := gitPushExec(parsed, "rev-parse", "--verify", "--quiet", "HEAD^{commit}"); err == nil {
		headSHA = strings.TrimSpace(out)
	}
	headBranch := ""
	if out, err := gitPushExec(parsed, "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil {
		headBranch = strings.TrimSpace(out)
	}

	resolveBranch := func(name string) pushTarget {
		if headBranch != "" && name == headBranch {
			return pushTarget{label: name, dir: top}
		}
		if wt, ok := wtBranches[name]; ok {
			return pushTarget{label: name, dir: wt}
		}
		if headSHA != "" {
			if out, err := gitPushExec(parsed, "rev-parse", "--verify", "--quiet", "refs/heads/"+name+"^{commit}"); err == nil {
				if strings.TrimSpace(out) == headSHA {
					return pushTarget{label: name, dir: top}
				}
			}
		}
		return pushTarget{
			label:      name,
			unknownWhy: fmt.Sprintf("branch %q is not checked out in any worktree and is not the same commit as HEAD", name),
		}
	}

	allBranches := func() ([]pushTarget, error) {
		out, err := gitPushExec(parsed, "for-each-ref", "--format=%(refname:short)", "refs/heads")
		if err != nil {
			return nil, err
		}
		var outTargets []pushTarget
		for _, line := range strings.Split(out, "\n") {
			name := strings.TrimSpace(line)
			if name != "" {
				outTargets = append(outTargets, resolveBranch(name))
			}
		}
		return outTargets, nil
	}

	if parsed.All {
		return allBranches()
	}

	if len(parsed.Refspecs) == 0 {
		return []pushTarget{{label: "HEAD", dir: top}}, nil
	}

	var targets []pushTarget
	for i := 0; i < len(parsed.Refspecs); i++ {
		raw := parsed.Refspecs[i]
		// Git treats `push <remote> tag <name>` as refs/tags/<name>:refs/tags/<name>.
		if raw == "tag" && i+1 < len(parsed.Refspecs) {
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
		if src == "" || src == "HEAD" || src == "@" {
			targets = append(targets, pushTarget{label: "HEAD", dir: top})
			continue
		}
		if strings.HasPrefix(src, "refs/heads/") {
			targets = append(targets, resolveBranch(strings.TrimPrefix(src, "refs/heads/")))
			continue
		}
		// Check if it names a local branch or tag.
		_, isBranchErr := gitPushExec(parsed, "show-ref", "--verify", "--quiet", "refs/heads/"+src)
		_, isTagErr := gitPushExec(parsed, "show-ref", "--verify", "--quiet", "refs/tags/"+src)
		if isBranchErr == nil {
			targets = append(targets, resolveBranch(src))
			continue
		}
		if isTagErr == nil && dstIsTagOnly {
			continue
		}
		// Arbitrary revision/commit expression: judge as HEAD only if it resolves to the same commit.
		if headSHA != "" {
			if out, err := gitPushExec(parsed, "rev-parse", "--verify", "--quiet", src+"^{commit}"); err == nil {
				if strings.TrimSpace(out) == headSHA {
					targets = append(targets, pushTarget{label: src, dir: top})
					continue
				}
			}
		}
		targets = append(targets, pushTarget{
			label:      src,
			unknownWhy: fmt.Sprintf("refspec %q is not checked out as HEAD in any worktree", src),
		})
	}
	return targets, nil
}

// PushGuard decides whether a git invocation may proceed based on tsp findings coverage and the
// repository's gate. It returns the message to write to stderr (empty when silent) and an exit
// code: ExitPushAllow (0), ExitPushBlock (1) or ExitPushError (2).
func PushGuard(args []string) (string, int) {
	parsed := ParseGitPushArgs(args)
	if !parsed.IsPush || parsed.Skip {
		return "", ExitPushAllow
	}
	// If the directory is not a git repository (or cannot be entered), stay silent and let git speak.
	topOut, err := gitPushExec(parsed, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", ExitPushAllow
	}
	top := strings.TrimSpace(topOut)
	if top == "" {
		return "", ExitPushAllow
	}

	enabled, err := feature.EnabledReadOnly(feature.PublishGuardID)
	if err != nil {
		return fmt.Sprintf("tsp: publish-guard internal error: %v\n", err), ExitPushError
	}
	if !enabled {
		return "", ExitPushAllow
	}

	targets, err := resolvePushTargets(parsed, top)
	if err != nil {
		return fmt.Sprintf("tsp: publish-guard internal error: %v\n", err), ExitPushError
	}
	if len(targets) == 0 {
		return "", ExitPushAllow
	}

	var warnFiles []string
	warnSeen := map[string]bool{}
	var warnUnknowns []string
	warnUnknownSeen := map[string]bool{}
	warnDir := top
	usePushExec := parsed.GitDir != "" || parsed.WorkTree != "" || os.Getenv("GIT_DIR") != "" || os.Getenv("GIT_WORK_TREE") != ""

	for _, t := range targets {
		var ans CoverageAnswer
		if t.unknownWhy != "" {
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
		} else if usePushExec && t.dir == top {
			ans, _ = coverageWithGit(t.dir, "", func(_ string, args ...string) (string, error) {
				return gitPushExec(parsed, args...)
			})
		} else {
			ans, _ = Coverage(t.dir, "")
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
				return formatBlockNotCovered(ans, targetDir(t, top)), ExitPushBlock
			}
			warnDir = targetDir(t, top)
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

	if len(warnFiles) > 0 && len(warnUnknowns) > 0 {
		return fmt.Sprintf("tsp: warning — production files not covered by TSP (%s) and coverage could not be verified (%s); run `%s` after TSP\n",
			quotePaths(warnFiles), strings.Join(warnUnknowns, "; "), recordCommand(warnDir)), ExitPushAllow
	}
	if len(warnFiles) > 0 {
		return fmt.Sprintf("tsp: warning — production files not covered by TSP (%s); run `%s` after TSP\n",
			quotePaths(warnFiles), recordCommand(warnDir)), ExitPushAllow
	}
	if len(warnUnknowns) > 0 {
		return fmt.Sprintf("tsp: warning — TSP coverage could not be verified (%s); run `%s` after TSP\n",
			strings.Join(warnUnknowns, "; "), recordCommand(warnDir)), ExitPushAllow
	}
	return "", ExitPushAllow
}

func targetDir(t pushTarget, fallback string) string {
	if t.dir != "" {
		return t.dir
	}
	return fallback
}

func formatBlockNotCovered(ans CoverageAnswer, dir string) string {
	what := quotePaths(ans.UncoveredFiles)
	scope := "Not covered: " + what
	if ans.Round > 0 {
		scope = fmt.Sprintf("Not covered (since round %d): %s", ans.Round, what)
	} else if ans.Branch != "" {
		scope = fmt.Sprintf("Not covered (no TSP round recorded for branch %s): %s", ans.Branch, what)
	}
	return strings.Join([]string{
		"tsp: push blocked — production files are not covered by a TSP run.",
		scope,
		"Why it matters: this repository requires TSP coverage before publishing, so changed code does not ship without defect witnesses.",
		fmt.Sprintf("Next: run TSP on this branch, commit the changes, then run `%s`", recordCommand(dir)),
		fmt.Sprintf("Only the user can waive this, by running `tsp check --no-test-needed \"<reason>\"` and committing `%s`.", check.WaiverName),
	}, "\n") + "\n"
}

func formatBlockUnknown(ans CoverageAnswer, dir string) string {
	reason := strings.TrimSpace(ans.Reason)
	if reason == "" {
		reason = "coverage could not be determined"
	}
	next := fmt.Sprintf("fix the issue above, then run `tsp findings coverage --cwd %s`", dir)
	lower := strings.ToLower(reason)
	switch {
	case strings.Contains(lower, "detached head") || strings.Contains(lower, "no stored coverage") || strings.Contains(lower, "partial scope"):
		next = fmt.Sprintf("switch to a branch (if detached), run TSP, commit the changes, then run `%s`", recordCommand(dir))
	case strings.Contains(lower, "no base branch") || strings.Contains(lower, "no common ancestor"):
		next = fmt.Sprintf("pass the base branch with `%s`", coverageCommand(dir))
	case strings.Contains(lower, "not checked out in any worktree"):
		next = "check out the branch in a worktree, run TSP, commit the changes, then run `tsp findings record --cwd <worktree>`"
	}
	return strings.Join([]string{
		"tsp: push blocked — TSP coverage could not be verified.",
		"Reason: " + reason,
		"Why it matters: this repository requires TSP coverage before publishing, and an unverified state cannot be assumed covered.",
		"Next: " + next,
		fmt.Sprintf("Only the user can waive this, by running `tsp check --no-test-needed \"<reason>\"` and committing `%s`.", check.WaiverName),
	}, "\n") + "\n"
}
