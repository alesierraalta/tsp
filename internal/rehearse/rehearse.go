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
	"sort"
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
	Change     string   `json:"change,omitempty"` // the change under rehearsal, short commit
	Companions []string `json:"companions,omitempty"`
	Verdict    Verdict  `json:"verdict"`
	Detail     string   `json:"detail,omitempty"`
}

// SelectionName names the entry that says which open pull requests were rehearsed and why the others were not.
// It is not a combination: its verdict is clean when the selection is complete and unavailable when it could not
// be made.
const SelectionName = "pr-selection"

// Options name what to rehearse. With lists companion refs, each rehearsed alongside the change in its own
// combination. PRs adds one combination per open pull request into the same base, fetched from Remote, at most
// MaxPRs of them. Plan is the evidence plan relative to the repository root; empty skips the evidence step.
type Options struct {
	Dir     string
	Base    string
	With    []string
	PRs     bool
	Remote  string
	MaxPRs  int
	Suite   string
	Plan    string
	Only    []string
	Timeout time.Duration
}

// Pull is an open pull request as the hosting service lists it.
type Pull struct {
	Number int
	Head   string
	Base   string
	Paths  []string
}

// Deps are the process boundaries. Git runs one git command in a directory. Suite runs the suite in a tree and
// says whether it held, with the reason when it did not. Admit replays the plan's evidence in a tree and answers
// the admission exit code (0 admitted, 1 refused, 2 unusable) and its output.
type Deps struct {
	Git   func(dir string, args ...string) (string, error)
	Pulls func(dir string) ([]Pull, error)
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
	overrides, err := gitOverrides(root, d)
	if err != nil {
		return nil, fmt.Errorf("%w: cannot inspect git configuration before rehearsal: %v", ErrUsage, err)
	}
	git := d.Git
	d.Git = func(dir string, args ...string) (string, error) {
		use := overrides
		if len(args) > 0 && args[0] == "fetch" {
			// A fetch reaches the operator's remote and needs the operator's own transport and credentials: an SSH
			// remote or a gh credential helper would otherwise fail every rehearsal.
			use = withoutTransportOverrides(overrides)
		}
		cmd := make([]string, 0, len(use)+len(args))
		return git(dir, append(append(cmd, use...), args...)...)
	}
	head, err := d.Git(root, "rev-parse", "HEAD")
	if err != nil {
		return nil, fmt.Errorf("%w: the repository has no commit to rehearse", ErrUsage)
	}
	if strings.HasPrefix(opts.Remote, "-") {
		return nil, fmt.Errorf("%w: remote %q must not start with '-'", ErrUsage, opts.Remote)
	}
	if _, err := d.Git(root, "rev-parse", "--verify", "--quiet", "--end-of-options", opts.Base+"^{commit}"); err != nil {
		return nil, fmt.Errorf("%w: base %q does not name a commit", ErrUsage, opts.Base)
	}
	for _, ref := range opts.With {
		if strings.HasPrefix(ref, "-") {
			return nil, fmt.Errorf("%w: companion %q must not start with '-'", ErrUsage, ref)
		}
		if _, err := d.Git(root, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}"); err != nil {
			return nil, fmt.Errorf("%w: companion %q does not name a commit", ErrUsage, ref)
		}
	}

	combos := []Combination{{Name: "base"}}
	for _, ref := range opts.With {
		combos = append(combos, Combination{Name: "base+" + ref, Companions: []string{ref}})
	}
	change := head
	if len(change) > 7 {
		change = change[:7]
	}
	var selection []Combination
	if opts.PRs {
		prs, chosen := selectPulls(root, head, opts, d)
		combos = append(combos, prs...)
		chosen.Change = change
		selection = []Combination{chosen}
	}
	for i := range combos {
		combos[i].Change = change
	}
	// A worktree sees commits only: an uncommitted change would be rehearsed without the part that is not committed,
	// and the answer would describe code nobody will merge.
	if status, err := d.Git(root, "status", "--porcelain"); err != nil {
		reason := fmt.Sprintf("cannot check working tree status: %v", err)
		for i := range combos {
			combos[i].Verdict, combos[i].Detail = Unavailable, reason
		}
		for i := range selection {
			selection[i].Verdict, selection[i].Detail = Unavailable, reason
		}
		return append(combos, selection...), nil
	} else if status != "" {
		const reason = "the change has uncommitted edits; commit them, then rehearse, so the worktrees see the change that will merge"
		for i := range combos {
			combos[i].Verdict, combos[i].Detail = Unavailable, reason
		}
		// Nothing ran, so the selection cannot claim anything was rehearsed.
		for i := range selection {
			selection[i].Verdict, selection[i].Detail = Unavailable, reason
		}
		return append(combos, selection...), nil
	}
	for i := range combos {
		if combos[i].Verdict != "" {
			continue
		}
		combos[i].Verdict, combos[i].Detail = rehearseOne(ctx, root, head, combos[i], opts, d)
	}
	return append(combos, selection...), nil
}

// selectPulls lists the open pull requests into the same base, skips the change's own, ranks those that touch the
// change's files first, keeps at most MaxPRs, and fetches each head. Every pull request it lists is accounted for
// in the selection entry, so a rehearsal of none is never mistaken for a clean integration.
func selectPulls(root, head string, opts Options, d Deps) ([]Combination, Combination) {
	selection := Combination{Name: SelectionName}
	if d.Pulls == nil {
		selection.Verdict, selection.Detail = Unavailable, "no way to list open pull requests"
		return nil, selection
	}
	pulls, err := d.Pulls(root)
	if err != nil {
		selection.Verdict, selection.Detail = Unavailable, "cannot list open pull requests: "+err.Error()
		return nil, selection
	}
	remote := opts.Remote
	if remote == "" {
		remote = "origin"
	}
	// The base may be spelled origin/main or refs/remotes/origin/main; the pull request side speaks the first form.
	baseBranch := strings.TrimPrefix(opts.Base, remote+"/")
	if full, err := d.Git(root, "rev-parse", "--abbrev-ref", opts.Base); err == nil && full != "" && full != "HEAD" {
		baseBranch = strings.TrimPrefix(full, remote+"/")
	}
	own, _ := d.Git(root, "rev-parse", "--abbrev-ref", "HEAD")
	picked, skipped := partitionPulls(pulls, own, baseBranch)
	picked, over := rankAndLimit(picked, changedPaths(root, opts.Base+"..."+head, d), opts.MaxPRs)
	skipped = append(skipped, over...)

	combos := make([]Combination, 0, len(picked))
	candidates := make([]string, 0, len(picked))
	for _, p := range picked {
		combos = append(combos, fetchPull(root, remote, p, d))
		candidates = append(candidates, fmt.Sprintf("#%d", p.Number))
	}
	selection.Verdict = Clean
	selection.Detail = fmt.Sprintf("%d of %d open pull requests into %s rehearsed", len(picked), len(pulls), baseBranch)
	if len(picked) == 0 {
		selection.Verdict = Unavailable
		selection.Detail = fmt.Sprintf("no rehearsable open pull requests into %s (%s)", baseBranch, selection.Detail)
	}
	if len(candidates) > 0 {
		selection.Detail += ": " + strings.Join(candidates, ", ")
	}
	if len(skipped) > 0 {
		selection.Detail += "; skipped " + strings.Join(skipped, ", ")
	}
	return combos, selection
}

// partitionPulls keeps the pull requests into baseBranch and names why each other one is skipped.
func partitionPulls(pulls []Pull, own, baseBranch string) (picked []Pull, skipped []string) {
	for _, p := range pulls {
		switch {
		case p.Head == own:
			skipped = append(skipped, fmt.Sprintf("#%d (this change)", p.Number))
		case p.Base != baseBranch:
			skipped = append(skipped, fmt.Sprintf("#%d (targets %s)", p.Number, p.Base))
		default:
			picked = append(picked, p)
		}
	}
	return picked, skipped
}

// rankAndLimit puts the pull requests that touch the change's files first and keeps at most limit (8 when unset),
// naming each one dropped by the limit.
func rankAndLimit(picked []Pull, changed map[string]bool, limit int) ([]Pull, []string) {
	overlaps := func(p Pull) bool {
		for _, path := range p.Paths {
			if changed[path] {
				return true
			}
		}
		return false
	}
	sort.SliceStable(picked, func(i, j int) bool {
		if a, b := overlaps(picked[i]), overlaps(picked[j]); a != b {
			return a
		}
		return picked[i].Number < picked[j].Number
	})
	if limit <= 0 {
		limit = 8
	}
	if len(picked) <= limit {
		return picked, nil
	}
	dropped := make([]string, 0, len(picked)-limit)
	for _, p := range picked[limit:] {
		dropped = append(dropped, fmt.Sprintf("#%d (over the limit of %d)", p.Number, limit))
	}
	return picked[:limit], dropped
}

// changedPaths names the files a commit range touches; a range git cannot read yields none, which only changes the
// ranking, never which pull requests are rehearsed.
func changedPaths(root, rangeSpec string, d Deps) map[string]bool {
	changed := map[string]bool{}
	paths, err := d.Git(root, "diff", "--name-only", "--no-renames", rangeSpec)
	if err != nil {
		return changed
	}
	for _, p := range strings.Split(paths, "\n") {
		if p != "" {
			changed[p] = true
		}
	}
	return changed
}

// fetchPull fetches one pull request's head into FETCH_HEAD and returns its combination, unavailable when the head
// cannot be fetched or read.
func fetchPull(root, remote string, p Pull, d Deps) Combination {
	combo := Combination{Name: fmt.Sprintf("base+#%d", p.Number)}
	if _, err := d.Git(root, "fetch", "--quiet", "--", remote, fmt.Sprintf("pull/%d/head", p.Number)); err != nil {
		combo.Verdict, combo.Detail = Unavailable, fmt.Sprintf("cannot fetch pull request #%d from %s: %v", p.Number, remote, err)
		return combo
	}
	sha, err := d.Git(root, "rev-parse", "FETCH_HEAD")
	if err != nil {
		combo.Verdict, combo.Detail = Unavailable, fmt.Sprintf("cannot read the fetched head of #%d: %v", p.Number, err)
		return combo
	}
	combo.Companions = []string{sha}
	return combo
}

func rehearseOne(ctx context.Context, root, head string, combo Combination, opts Options, d Deps) (Verdict, string) {
	companions := combo.Companions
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
			"merge", "--no-edit", "--quiet", "--", ref); err != nil {
			conflicted, _ := d.Git(tree, "diff", "--name-only", "--diff-filter=U")
			_, _ = d.Git(tree, "merge", "--abort")
			// A companion is named as the operator knows it (a ref, or #N for a pull request fetched by hash).
			label := strings.TrimPrefix(combo.Name, "base+")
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
	if ctx.Err() != nil {
		return Unavailable, "rehearsal interrupted"
	}
	if err != nil {
		return Unavailable, "the suite could not run: " + err.Error()
	}
	if !held {
		return SuiteFailure, detail
	}
	if opts.Plan == "" {
		return Clean, ""
	}
	body, err := os.ReadFile(filepath.Join(tree, opts.Plan))
	if err != nil {
		return Unavailable, fmt.Sprintf("the evidence plan %s cannot be read in this combination: %v", opts.Plan, err)
	}
	if len(body) == 0 {
		return Unavailable, fmt.Sprintf("the evidence plan %s is empty in this combination", opts.Plan)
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

// gitOverrides disables the operator-configured callbacks a rehearsal is not: hooks and fsmonitor, which a merge
// does not need, and merge drivers, which would decide a conflict the hosting service's merge would report. Checkout
// filters stay on: they are how the repository turns what it stores into the files a suite reads (Git LFS), so a
// rehearsal checks out exactly as a clone does. Read keys only: the values are commands and may carry private
// arguments.
func gitOverrides(root string, d Deps) ([]string, error) {
	keys, err := d.Git(root, "config", "--name-only", "--list")
	if err != nil {
		return nil, err
	}
	overrides := []string{"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "core.sshCommand=false", "-c", "credential.helper="}
	for _, key := range strings.Split(keys, "\n") {
		if (strings.HasPrefix(key, "merge.") && strings.HasSuffix(key, ".driver")) ||
			(strings.HasPrefix(key, "diff.") && strings.HasSuffix(key, ".textconv")) {
			overrides = append(overrides, "-c", key+"=false")
		}
	}
	return overrides, nil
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

// withoutTransportOverrides drops the overrides that disable the operator's SSH command and credential helper.
func withoutTransportOverrides(overrides []string) []string {
	kept := make([]string, 0, len(overrides))
	for i := 0; i+1 < len(overrides); i += 2 {
		if v := overrides[i+1]; strings.HasPrefix(v, "core.sshCommand=") || strings.HasPrefix(v, "credential.helper=") {
			continue
		}
		kept = append(kept, overrides[i], overrides[i+1])
	}
	return kept
}
