// Package rehearse answers what happens when a committed change integrates: the change merged onto a base, alone
// and next to each companion branch, each combination built in a throwaway worktree, run through the suite and
// the change's admitted evidence, and judged on its own. The operator's checkout is never touched.
package rehearse

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Verdict is the outcome of one combination. Only Clean means it ran and held; Unavailable means it could not be
// judged, which is never a pass.
type Verdict string

const (
	Clean           Verdict = "clean"
	MergeConflict   Verdict = "merge-conflict"
	SuiteFailure    Verdict = "suite-failure"
	RefusedEvidence Verdict = "refused-evidence"
	Unavailable     Verdict = "unavailable"
)

// Combination is one rehearsed integration: the base, the change, and the companions merged with it.
type Combination struct {
	Name       string   `json:"name"`
	Companions []string `json:"companions,omitempty"`
	Verdict    Verdict  `json:"verdict"`
	Detail     string   `json:"detail,omitempty"`
}

// Options name what to rehearse. With lists companion refs, each rehearsed alongside the change in its own
// combination. Plan is the evidence plan relative to the repository root; empty skips the evidence step.
type Options struct {
	Dir     string
	Base    string
	With    []string
	Suite   string
	Plan    string
	Only    []string
	Timeout time.Duration
}

// Deps are the process boundaries. Git runs one git command in a directory. Suite runs the suite in a tree and
// says whether it held, with the reason when it did not. Admit replays the plan's evidence in a tree and answers
// the admission exit code (0 admitted, 1 refused, 2 unusable) and its output.
type Deps struct {
	Git   func(dir string, args ...string) (string, error)
	Suite func(ctx context.Context, dir, command string, timeout time.Duration) (held bool, detail string, err error)
	Admit func(ctx context.Context, dir, plan string, only []string, timeout time.Duration) (code int, output string)
}

// ErrUsage marks a request rehearse cannot start from, before any combination is built.
var ErrUsage = errors.New("rehearse")

// Run rehearses the base combination and one combination per companion, in that order.
func Run(ctx context.Context, opts Options, d Deps) ([]Combination, error) {
	if strings.TrimSpace(opts.Base) == "" {
		return nil, fmt.Errorf("%w: no base to rehearse against: pass --base", ErrUsage)
	}
	root, err := d.Git(opts.Dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, fmt.Errorf("%w: %s is not inside a git repository", ErrUsage, opts.Dir)
	}
	head, err := d.Git(root, "rev-parse", "HEAD")
	if err != nil {
		return nil, fmt.Errorf("%w: the repository has no commit to rehearse", ErrUsage)
	}
	if _, err := d.Git(root, "rev-parse", "--verify", "--quiet", opts.Base+"^{commit}"); err != nil {
		return nil, fmt.Errorf("%w: base %q does not name a commit", ErrUsage, opts.Base)
	}

	combos := []Combination{{Name: "base"}}
	for _, ref := range opts.With {
		combos = append(combos, Combination{Name: "base+" + ref, Companions: []string{ref}})
	}
	// A worktree sees commits only: an uncommitted change would be rehearsed without the part that is not committed,
	// and the answer would describe code nobody will merge.
	if status, err := d.Git(root, "status", "--porcelain", "--untracked-files=no"); err != nil || status != "" {
		for i := range combos {
			combos[i].Verdict = Unavailable
			combos[i].Detail = "the change has uncommitted edits; commit them, then rehearse, so the worktrees see the change that will merge"
		}
		return combos, nil
	}
	for i := range combos {
		combos[i].Verdict, combos[i].Detail = rehearseOne(ctx, root, head, combos[i].Companions, opts, d)
	}
	return combos, nil
}

func rehearseOne(ctx context.Context, root, head string, companions []string, opts Options, d Deps) (Verdict, string) {
	work, err := os.MkdirTemp("", "tsp-rehearse-")
	if err != nil {
		return Unavailable, "cannot make a worktree directory: " + err.Error()
	}
	tree := filepath.Join(work, "tree")
	defer func() {
		_, _ = d.Git(root, "worktree", "remove", "--force", tree)
		os.RemoveAll(work)
	}()
	if _, err := d.Git(root, "worktree", "add", "--detach", "--quiet", tree, opts.Base); err != nil {
		return Unavailable, fmt.Sprintf("cannot check out %s: %v", opts.Base, err)
	}
	for _, ref := range append([]string{head}, companions...) {
		// The merge commit lives only in the throwaway tree, so it carries its own identity rather than the operator's.
		if _, err := d.Git(tree, "-c", "user.name=tsp rehearse", "-c", "user.email=rehearse@tsp.invalid", "-c", "commit.gpgsign=false",
			"merge", "--no-edit", "--quiet", ref); err != nil {
			conflicted, _ := d.Git(tree, "diff", "--name-only", "--diff-filter=U")
			_, _ = d.Git(tree, "merge", "--abort")
			label := ref
			if ref == head {
				label = "the change"
			}
			if conflicted == "" {
				return Unavailable, fmt.Sprintf("cannot merge %s onto %s: %v", label, opts.Base, err)
			}
			return MergeConflict, fmt.Sprintf("merging %s conflicts in %s", label, strings.ReplaceAll(conflicted, "\n", ", "))
		}
	}
	if strings.TrimSpace(opts.Suite) == "" {
		return Unavailable, "no suite to run: pass --suite"
	}
	held, detail, err := d.Suite(ctx, tree, opts.Suite, opts.Timeout)
	if err != nil {
		return Unavailable, "the suite could not run: " + err.Error()
	}
	if !held {
		return SuiteFailure, detail
	}
	if opts.Plan == "" {
		return Clean, ""
	}
	if _, err := os.Stat(filepath.Join(tree, opts.Plan)); err != nil {
		return Unavailable, fmt.Sprintf("the evidence plan %s is not in this combination", opts.Plan)
	}
	code, output := d.Admit(ctx, tree, filepath.Join(tree, opts.Plan), opts.Only, opts.Timeout)
	switch code {
	case 0:
		return Clean, ""
	case 1:
		return RefusedEvidence, output
	default:
		return Unavailable, "the evidence could not be replayed: " + output
	}
}

// Exit is the process status a rehearsal carries: 1 when any combination broke, else 2 when any could not be
// judged, else 0.
func Exit(combos []Combination) int {
	code := 0
	for _, c := range combos {
		switch c.Verdict {
		case Clean:
		case Unavailable:
			if code == 0 {
				code = 2
			}
		default:
			return 1
		}
	}
	return code
}
