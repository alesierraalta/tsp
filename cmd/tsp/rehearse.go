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
		Dir: *cwd, Base: *baseRef, With: with, Suite: *suite, Plan: *planPath,
		Only: splitList(*only), Timeout: *timeout,
	}, rehearse.Deps{Git: rehearseGit, Suite: rehearseSuite, Admit: rehearseAdmit})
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

func rehearseSuite(_ context.Context, dir, command string, timeout time.Duration) (bool, string, error) {
	res, err := bench.RunSuite(dir, command, timeout)
	if err != nil {
		return false, "", err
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
