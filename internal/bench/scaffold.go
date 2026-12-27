package bench

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/alesierraalta/tsp/internal/hookcmd"
)

// SuiteResult is the fixture's own suite outcome before the agent touches it.
type SuiteResult struct {
	Command  string `json:"command"`
	ExitCode int    `json:"exit_code"`
	Passed   int    `json:"passed"`
	Failed   int    `json:"failed"`
	Green    bool   `json:"green"`
	Output   string `json:"output,omitempty"` // tail only
}

// FixtureDir is the case subdirectory copied into every workspace.
const FixtureDir = "fixture"

// Scaffold copies a case's fixture into ws, commits it, and returns the suite outcome.
// The answer key is never copied: it lives beside the fixture, not inside it, and the copy is
// verified afterwards.
func Scaffold(caseDir, ws string, key Key, suiteTimeout time.Duration) (SuiteResult, error) {
	src := filepath.Join(caseDir, FixtureDir)
	if st, err := os.Stat(src); err != nil || !st.IsDir() {
		return SuiteResult{}, fmt.Errorf("case %s has no %s directory", caseDir, FixtureDir)
	}
	if err := os.MkdirAll(ws, 0o755); err != nil {
		return SuiteResult{}, err
	}
	if err := copyTree(src, ws); err != nil {
		return SuiteResult{}, fmt.Errorf("copy fixture: %w", err)
	}
	if _, err := os.Stat(filepath.Join(ws, KeyFile)); err == nil {
		return SuiteResult{}, errors.New("answer key leaked into the workspace")
	}
	if err := refuseGitDirFile(ws); err != nil {
		return SuiteResult{}, err
	}
	// The commit identity keeps its pre-rename name on purpose: recorded runs were scaffolded under it, and
	// the scaffold commit must stay the same object for a run today as for the runs it is compared with.
	for _, args := range [][]string{
		{"init", "-q"},
		{"config", "--local", "user.email", "bench@rdd-plus"},
		{"config", "--local", "user.name", "rdd-plus bench"},
		{"add", "-A"},
		{"commit", "-qm", "fixture"},
	} {
		if out, err := scaffoldGit(ws, args...); err != nil {
			return SuiteResult{}, fmt.Errorf("git %s: %v: %s", args[0], err, strings.TrimSpace(out))
		}
	}
	if err := verifyScaffoldGitDir(ws); err != nil {
		return SuiteResult{}, err
	}
	return RunSuite(ws, key.Suite, suiteTimeout)
}

// RunSuite executes the fixture suite command in ws and parses pass/fail counts best-effort. A command the
// shared splitter cannot read is refused before any subprocess runs: the words read so far are the head of a
// command nobody wrote, because an unterminated quote is dropped rather than kept, so `sh -c "touch x` would
// run `touch x` and the run would record a suite failure the fixture never had. The refused result keeps the
// command it could not read, so the caller can report which suite was unreadable.
func RunSuite(ws, suite string, timeout time.Duration) (SuiteResult, error) {
	res := SuiteResult{Command: suite, ExitCode: -1}
	fields, err := hookcmd.ShellWords(suite)
	if err != nil {
		return res, err
	}
	if len(fields) == 0 {
		return res, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	argv := suiteArgv(ws, fields)
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = ws
	cmd.Env = benchGitEnv(ws)
	boundProcessTree(cmd)
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err = runBounded(cmd)
	if err == nil {
		res.ExitCode = 0
	} else if ee := (&exec.ExitError{}); errors.As(err, &ee) {
		res.ExitCode = ee.ExitCode()
	}
	res.Passed, res.Failed = parseCounts(buf.String())
	res.Green = res.ExitCode == 0
	res.Output = tail(buf.String(), 2000)
	return res, nil
}

var (
	nodePass = regexp.MustCompile(`(?m)^ℹ pass (\d+)`)
	nodeFail = regexp.MustCompile(`(?m)^ℹ fail (\d+)`)
	goOK     = regexp.MustCompile(`(?m)^ok\s`)
	goFail   = regexp.MustCompile(`(?m)^(FAIL|--- FAIL)`)
)

// parseCounts understands node --test summaries and go test package lines.
func parseCounts(out string) (passed, failed int) {
	if m := nodePass.FindStringSubmatch(out); m != nil {
		passed, _ = strconv.Atoi(m[1])
		if f := nodeFail.FindStringSubmatch(out); f != nil {
			failed, _ = strconv.Atoi(f[1])
		}
		return passed, failed
	}
	return len(goOK.FindAllString(out, -1)), len(goFail.FindAllString(out, -1))
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[len(s)-n:]
}

func gitRun(dir string, args ...string) (string, error) {
	return gitCommand(dir, nil, args...)
}

// scaffoldGit runs the git commands that build a workspace. Only they, and the fixture suite RunSuite starts, drop
// the inherited GIT_* variables that name a repository and get the ceiling, so a bench started from a shell that
// exported GIT_DIR — or from under the operator's own checkout — still writes into this workspace alone (#501,
// #610). gitRun keeps the inherited environment, because the bench's later questions about a workspace ask what
// git itself resolves there: the enclosing-root refusal in commitWorkspace needs to see the repository around the
// workspace, not a ceiling.
func scaffoldGit(dir string, args ...string) (string, error) {
	return gitCommand(dir, benchGitEnv(dir), args...)
}

// gitCommand runs git in dir with env, or with the inherited environment when env is nil.
func gitCommand(dir string, env []string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// withoutGitRepoVars drops the inherited git variables that name a repository, its object store, or its config
// file, so a bench started from a shell that exported GIT_DIR scaffolds its own workspace instead of that shell's
// repository. GIT_CONFIG_GLOBAL is kept on purpose: it carries no repository identity, and the scaffold writes its
// own identity with --local, so leaving the operator's global config readable changes nothing here. The ceiling is
// not stripped here because benchProcessEnv already replaces any inherited one.
func withoutGitRepoVars(environ []string) []string {
	out := make([]string, 0, len(environ))
	for _, entry := range environ {
		if key, _, ok := strings.Cut(entry, "="); !ok || isInheritedGitRepoVar(key) {
			continue
		}
		out = append(out, entry)
	}
	return out
}

func isInheritedGitRepoVar(key string) bool {
	switch key {
	case "GIT_DIR",
		"GIT_WORK_TREE",
		"GIT_INDEX_FILE",
		"GIT_OBJECT_DIRECTORY",
		"GIT_ALTERNATE_OBJECT_DIRECTORIES",
		"GIT_COMMON_DIR",
		"GIT_CONFIG",
		"GIT_CONFIG_COUNT",
		"GIT_NAMESPACE":
		return true
	}
	return strings.HasPrefix(key, "GIT_CONFIG_KEY_") || strings.HasPrefix(key, "GIT_CONFIG_VALUE_")
}

// refuseGitDirFile refuses a workspace whose .git is already a file — a gitdir pointer a fixture shipped or an
// earlier run left — before the first git write reaches it. `git init` in such a workspace re-initialises the
// repository the pointer names, and the config step after it writes the bench identity into that repository, so
// reading the git dir afterwards would report the leak only once it had happened (#501).
func refuseGitDirFile(ws string) error {
	gitPath := filepath.Join(ws, ".git")
	info, err := os.Lstat(gitPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if info.IsDir() {
		return nil
	}
	return fmt.Errorf("%s is a file, want the workspace's own git directory: the scaffold would adopt the repository it points at", gitPath)
}

// verifyScaffoldGitDir refuses a workspace that did not become the root of its own repository. Anything else — an
// inherited GIT_DIR, a .git pointer file, a workspace inside another checkout — would make every later bench
// commit land in someone else's repository (#501). The command is read from inside ws and must answer `.git`,
// git's own spelling for the workspace's directory: an absolute spelling would also have to match git's
// resolution of symlinked paths, which it need not.
func verifyScaffoldGitDir(ws string) error {
	out, err := scaffoldGit(ws, "rev-parse", "--git-dir")
	if err != nil {
		return fmt.Errorf("git -C %s rev-parse --git-dir: %v: %s", ws, err, strings.TrimSpace(out))
	}
	if got := strings.TrimSpace(out); got != ".git" {
		return fmt.Errorf("git -C %s rev-parse --git-dir = %q, want %q", ws, got, ".git")
	}
	return nil
}

// copyTree copies files and directories, following the source's permissions. A symlink is copied as a
// symlink only when its target stays inside src, so a fixture still cannot reach outside itself; any other
// link is skipped.
// cleanWorkspaceForRerun removes a leftover workspace from an earlier attempt of the same unit, so
// the scaffold starts from an empty workspace. A workspace whose .git is a file is left untouched:
// that pointer is the hazard refuseGitDirFile exists to refuse, and deleting it would hide the guard.
func cleanWorkspaceForRerun(ws string) error {
	gitPath := filepath.Join(ws, ".git")
	if info, err := os.Lstat(gitPath); err == nil && !info.IsDir() {
		return nil
	}
	return removeTree(ws)
}

// removeTree deletes path even when it holds read-only directories, as a Go module cache does: each
// directory is made writable first, because RemoveAll cannot unlink entries from a directory without
// write permission. A path that is already gone is not an error.
func removeTree(path string) error {
	_ = filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			_ = os.Chmod(p, 0o700)
		}
		return nil
	})
	return os.RemoveAll(path)
}

func copyTree(src, dst string) error {
	return walkTree(src, src, dst, false)
}

// copyTreeWithoutRepo copies src into dst as copyTree does, leaving out the repository at the top of src: a
// staged tree is given its own identity when a caller-supplied suite may ask git where it runs, and copying .git
// only to delete it again is a whole tree's worth of io nothing reads (#653 review 1, finding 5).
func copyTreeWithoutRepo(src, dst string) error {
	return walkTree(src, src, dst, true)
}

// walkTree copies src into dst, judging every symlink against root — the tree a link must stay inside — so a link
// in a subdirectory that names a path at the top of the copy stays a link.
func walkTree(src, root, dst string, skipRepo bool) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if skipRepo && rel == ".git" {
			// A .git directory is the repository to leave out; a .git file is a linked worktree's pointer, and
			// skipping its directory would drop every neighbour the tree holds (#653 review 2, S1).
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		target := filepath.Join(dst, rel)
		if d.Type()&fs.ModeSymlink != 0 {
			// A link stays a link: suites that test link handling fail when the copy drops it. An overlay
			// carrying the same link replaces the one already there.
			link, err := os.Readlink(p)
			if err != nil {
				return err
			}
			if !chainStaysInside(root, p, link) {
				return nil
			}
			if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
				return err
			}
			return os.Symlink(link, target)
		}
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		info, err := d.Info()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			out.Close()
			return err
		}
		return out.Close()
	})
}

// linkStaysInside reports whether a relative link at path p, read as target, resolves inside root.
func linkStaysInside(root, p, target string) bool {
	if filepath.IsAbs(target) {
		return false
	}
	return within(root, filepath.Join(filepath.Dir(p), target))
}

func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// maxHops is how many links one chain may follow before it is read as a cycle, as Linux does.
const maxHops = 40

// chainStaysInside holds every link that the link at p passes through to linkStaysInside, and where the chain ends
// to the same tree. A path the source does not hold ends the chain, as a single dangling link does.
func chainStaysInside(root, p, target string) bool {
	hops := 0
	var follow func(p, target string) (string, bool)
	follow = func(p, target string) (string, bool) {
		if hops++; hops > maxHops || !linkStaysInside(root, p, target) {
			return "", false
		}
		at := filepath.Dir(p)
		for _, part := range strings.Split(filepath.ToSlash(target), "/") {
			// Join resolves ".." against at, which by now holds no link.
			at = filepath.Join(at, part)
			if info, err := os.Lstat(at); part == ".." || err != nil || info.Mode()&fs.ModeSymlink == 0 {
				continue
			}
			link, err := os.Readlink(at)
			if err != nil {
				return "", false
			}
			end, ok := follow(at, link)
			if !ok {
				return "", false
			}
			at = end
		}
		return at, within(root, at)
	}
	_, ok := follow(p, target)
	return ok
}
