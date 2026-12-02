package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/alesierraalta/tsp/internal/admit"
	"github.com/alesierraalta/tsp/internal/bench"
	"github.com/alesierraalta/tsp/internal/rehearse"
)

// runRehearse merges the committed change onto a base, alone and next to each --with ref, and reports per
// combination whether it is clean, conflicts, fails the suite, refuses the change's evidence, or could not run.
func runRehearse(args []string) int {
	fs := flag.NewFlagSet("rehearse", flag.ContinueOnError)
	cwd := fs.String("cwd", ".", "directory inside the repository whose HEAD is the change")
	baseRef := fs.String("base", "", "ref the change integrates into, e.g. origin/main")
	suite := fs.String("suite", "", "command that runs the suite in each combination")
	planPath := fs.String("plan", "", "evidence plan, relative to the repository root, whose rows are replayed in each combination (never recorded)")
	only := fs.String("only", "", "comma-separated evidence ids to replay; empty replays every admitted row")
	timeout := fs.Duration("timeout", 10*time.Minute, "bound for the suite and for each evidence command, per combination")
	asJSON := fs.Bool("json", false, "print the combinations as a JSON array")
	prs := fs.Bool("prs", false, "also rehearse next to each open pull request into the same base, listed with gh and fetched as pull/N/head")
	remote := fs.String("remote", "origin", "remote the pull request heads are fetched from (--prs)")
	maxPRs := fs.Int("max-prs", 8, "most pull requests rehearsed; those touching the change's files come first (--prs)")
	var with []string
	fs.Func("with", "companion ref merged with the change in its own combination; repeat for each", func(v string) error {
		if v = strings.TrimSpace(v); v != "" {
			with = append(with, v)
		}
		return nil
	})
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}

	combos, err := rehearse.Run(context.Background(), rehearse.Options{
		Dir: *cwd, Base: *baseRef, With: with, PRs: *prs, Remote: *remote, MaxPRs: *maxPRs,
		Suite: *suite, Plan: *planPath, Only: splitList(*only), Timeout: *timeout,
	}, rehearse.Deps{Git: rehearseGit, Pulls: rehearsePulls, Suite: rehearseSuite, Admit: rehearseAdmit})
	if err != nil {
		// Nothing was rehearsed, so nothing was judged: the same 2 every unjudged rehearsal carries.
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if *asJSON {
		encoded, err := json.MarshalIndent(combos, "", "  ")
		if err != nil {
			fmt.Fprintln(os.Stderr, "rehearse:", err)
			return 2
		}
		fmt.Println(string(encoded))
	} else {
		for _, c := range combos {
			line := fmt.Sprintf("%-24s %s", c.Name, c.Verdict)
			if c.Detail != "" {
				line += ": " + firstLines(c.Detail, 3)
			}
			fmt.Println(line)
		}
	}
	return rehearse.Exit(combos)
}

func rehearseGit(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return strings.TrimSpace(string(out)), fmt.Errorf("%v: %s", err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(string(out)), nil
}

// rehearsePulls lists the open pull requests with gh. Without gh there is no list, and the rehearsal says so
// instead of rehearsing none and calling the change clean.
func rehearsePulls(dir string) ([]rehearse.Pull, error) {
	if _, err := exec.LookPath("gh"); err != nil {
		return nil, fmt.Errorf("gh is not on PATH, so the open pull requests cannot be listed: install gh or name refs with --with")
	}
	cmd := exec.Command("gh", "pr", "list", "--state", "open", "--limit", "100", "--json", "number,headRefName,baseRefName,files")
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("gh pr list: %v: %s", err, strings.TrimSpace(stderr.String()))
	}
	var listed []struct {
		Number      int    `json:"number"`
		HeadRefName string `json:"headRefName"`
		BaseRefName string `json:"baseRefName"`
		Files       []struct {
			Path string `json:"path"`
		} `json:"files"`
	}
	if err := json.Unmarshal(out, &listed); err != nil {
		return nil, fmt.Errorf("gh pr list printed something that is not a pull request list: %v", err)
	}
	pulls := make([]rehearse.Pull, 0, len(listed))
	for _, p := range listed {
		pull := rehearse.Pull{Number: p.Number, Head: p.HeadRefName, Base: p.BaseRefName}
		for _, f := range p.Files {
			pull.Paths = append(pull.Paths, f.Path)
		}
		pulls = append(pulls, pull)
	}
	return pulls, nil
}

func rehearseSuite(_ context.Context, dir, command string, timeout time.Duration) (bool, string, error) {
	res, err := bench.RunSuite(dir, command, timeout)
	if err != nil {
		return false, "", err
	}
	// RunSuite leaves -1 when no process ran at all: a missing command or a suite that was killed. That is no
	// verdict about the combination, so it is unavailable, never a failure the change caused.
	if res.ExitCode < 0 {
		return false, "", fmt.Errorf("cannot run %q to completion: %s", command, strings.TrimSpace(res.Output))
	}
	if res.Green {
		return true, "", nil
	}
	return false, fmt.Sprintf("%s exited %d: %s", command, res.ExitCode, strings.TrimSpace(res.Output)), nil
}

// rehearseAdmit replays the plan's evidence inside the combination's tree. It calls admission in-process, never
// `plan admit --execute`, so the operator's admitted-base record is not overwritten by a throwaway tree.
func rehearseAdmit(_ context.Context, dir, plan string, only []string, timeout time.Duration) (int, string) {
	var out, errs bytes.Buffer
	code := admit.Run(admit.Request{Path: plan, Execute: true, Timeout: timeout, Only: only, Dir: dir},
		admit.Deps{Run: runShell, Replay: admit.Replay, Out: &out, Err: &errs})
	return code, strings.TrimSpace(errs.String() + "\n" + out.String())
}

// firstLines keeps a detail readable on one row of the text report; --json carries it whole.
func firstLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = append(lines[:n], "…")
	}
	return strings.Join(lines, " / ")
}
