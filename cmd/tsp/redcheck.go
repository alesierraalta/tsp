// tsp is a deterministic companion for the testing discipline: it installs the skills,
// wires the Stop hook that keeps them invoked, and reports what the environment can do.
package main

import (
	"encoding/json"
	"flag"
	"fmt"

	"github.com/alesierraalta/tsp/internal/bench"
	"os"
	"slices"
	"strings"
	"time"
)

// exitArtifact is what the CLI returns when its machine-readable output could not be written: the run

func runRedcheck(args []string) int {
	fs := flag.NewFlagSet("redcheck", flag.ContinueOnError)
	cwd := fs.String("cwd", ".", "directory inside the repository to check")
	suite := fs.String("suite", "", "test command: go test, pytest, node --test, jest, vitest run (also npx), cargo test (tests/ witnesses, not inline unit tests); default: Go packages, changed Python/Node files, or package.json test runner")
	timeout := fs.Duration("timeout", 5*time.Minute, "cap for each suite run")
	since := fs.String("since", "", "judge the tests the working tree changed against this commit instead of HEAD: the commit the work unit started from, so a test committed with its unit is still judged against the code before it (the range `tsp check --since` reads)")
	falsify := fs.Bool("falsify", false, "run the changed tests again with the working tree's source change as the candidate fix, name each test witness, wrong_reason, pins_nothing or inverted, save that source diff under <git-dir>/tsp/falsify/, and restore the source files to HEAD")
	asJSON := fs.Bool("json", false, "print one JSON object {test_files, red, pins_nothing, new_code, uncollected, exit} (or {error, exit} on failure) on stdout instead of text")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	if flagSet(fs, "since") && strings.TrimSpace(*since) == "" {
		if *asJSON {
			return printRedcheckError("redcheck: --since names no ref: pass the commit this work unit started from", 2)
		}
		fmt.Println("tsp redcheck: --since names no ref: pass the commit this work unit started from")
		return 2
	}
	if *falsify {
		if *asJSON {
			return printRedcheckError("redcheck: --json cannot be combined with --falsify", 2)
		}
		// Falsify judges the working tree's candidate fix against HEAD and restores the source to HEAD, so a
		// --since revision would name a base it never judges: silently answering about HEAD is the
		// typo-as-answer the blank --since check above refuses, so the combination is refused the same way.
		if strings.TrimSpace(*since) != "" {
			fmt.Println("tsp redcheck: --falsify judges the working tree's candidate fix against HEAD and restores the source to HEAD, so it cannot take --since: drop one of the two")
			return 2
		}
		return runFalsify(*cwd, *suite, *timeout)
	}
	// The TSP run and the check that follows it judge the same revision: --since names the base both read,
	// and the text path names that revision instead of assuming HEAD.
	base := strings.TrimSpace(*since)
	judge := bench.RedCheck
	if base != "" {
		judge = func(dir, suite string, timeout time.Duration) (bench.RedCheckReport, error) {
			return bench.RedCheckAt(dir, suite, base, timeout)
		}
	} else {
		base = "HEAD"
	}
	rep, err := judge(*cwd, *suite, *timeout)
	if err != nil {
		if *asJSON {
			return printRedcheckError(err.Error(), 2)
		}
		fmt.Println("tsp redcheck:", err)
		return 2
	}
	recordable := len(rep.Red)
	rep = rep.Listed()
	code := redcheckCode(rep, recordable)
	if *asJSON {
		return printRedcheckJSON(rep, code)
	}
	if len(rep.TestFiles) == 0 && len(rep.Uncollected) == 0 {
		fmt.Printf("tsp redcheck: no test file was added or changed since %s, so no defect is pinned.\n", base)
		return 1
	}
	fmt.Println("tsp redcheck:", rep.Suite)
	for _, name := range rep.Red {
		fmt.Println("fails on the unmodified code:", name)
	}
	for _, name := range rep.PinsNothing {
		fmt.Println("passes on the unmodified code:", name)
	}
	for _, u := range rep.Uncollected {
		if !slices.Contains(rep.Ignored.Files, u.File) {
			fmt.Printf("could not collect: %s (%s)\n", u.File, u.Reason)
		}
	}
	if len(rep.Ignored.Files) > 0 {
		fmt.Println("ignored by git, so not covered by any round:", strings.Join(rep.Ignored.Files, ", "))
	}
	// The conclusion speaks only for what was judged; the lines above name the rest.
	scope := "new"
	if len(rep.Uncollected) > len(rep.Ignored.Files) || len(rep.NewCode) > 0 {
		scope = "judged"
	}
	switch {
	case code == 2:
		if rep.Hidden != "" {
			fmt.Println(rep.Hidden)
		}
		fmt.Println("nothing was judged, so no defect is pinned.")
		return 2
	case len(rep.TestFiles) == 0:
		fmt.Println("no changed test file was judged, so no defect is pinned.")
		return 1
	case len(rep.Red) == 0 && len(rep.PinsNothing) == 0:
		fmt.Println("no new test was found in the changed files, so no defect is pinned.")
		return 1
	case len(rep.Red) == 0:
		fmt.Println("no " + scope + " test fails on the unmodified code, so none of them pins a defect: change the input or setup until a test fails for the reason the contract names, or report the defect as unconfirmed.")
		return 1
	case len(rep.PinsNothing) > 0:
		fmt.Printf("%d new test(s) pass on the unmodified code: keep them only as checks of promises the code keeps; they are not evidence of a defect.\n", len(rep.PinsNothing))
		return 0
	}
	fmt.Println("every " + scope + " test fails on the unmodified code.")
	return 0
}

// redcheckCode is 0 with a witness a round can record, 2 when no changed test was judged, and 1 otherwise.
func redcheckCode(rep bench.RedCheckReport, recordable int) int {
	switch {
	case recordable > 0:
		return 0
	case rep.NothingRan, len(rep.NewCode) == 0 && len(rep.Uncollected) > rep.Unselected && !slices.ContainsFunc(rep.TestFiles, func(file string) bool {
		return !slices.ContainsFunc(rep.Uncollected, func(u bench.Uncollected) bool { return u.File == file })
	}):
		return 2
	}
	return 1
}

func printRedcheckJSON(rep bench.RedCheckReport, code int) int {
	payload := struct {
		TestFiles   []string            `json:"test_files"`
		Red         []string            `json:"red"`
		PinsNothing []string            `json:"pins_nothing"`
		NewCode     []string            `json:"new_code"`
		Uncollected []bench.Uncollected `json:"uncollected"`
		Exit        int                 `json:"exit"`
	}{
		TestFiles:   nonNilSlice(rep.TestFiles),
		Red:         nonNilSlice(rep.Red),
		PinsNothing: nonNilSlice(rep.PinsNothing),
		NewCode:     nonNilSlice(rep.NewCode),
		Uncollected: nonNilSlice(rep.Uncollected),
		Exit:        code,
	}
	return writeRedcheckJSON(payload, code)
}

func printRedcheckError(msg string, code int) int {
	return writeRedcheckJSON(struct {
		Error string `json:"error"`
		Exit  int    `json:"exit"`
	}{Error: msg, Exit: code}, code)
}

func writeRedcheckJSON(v any, code int) int {
	body, err := json.Marshal(v)
	if err != nil {
		fmt.Fprintln(os.Stderr, "tsp redcheck: encode json:", err)
		return 2
	}
	if wrote := writeJSONDocument("tsp redcheck", os.Stdout, body); wrote != 0 {
		return wrote
	}
	return code
}

// runFalsify prints the green half's verdict per changed test, then what it saved and restored. The exit code
// is the one an agent acts on: 0 when at least one witness exists, 1 when none does, 2 when nothing could be
// judged or the restore could not be proven.
func runFalsify(cwd, suite string, timeout time.Duration) int {
	rep, err := bench.Falsify(cwd, suite, timeout)
	if rep.Suite != "" {
		fmt.Println("tsp redcheck --falsify:", rep.Suite)
	}
	for _, v := range rep.Verdicts {
		fmt.Printf("%s: %s\n", v.Verdict, v.Test)
	}
	for _, u := range rep.Uncollected {
		fmt.Printf("could not collect: %s (%s)\n", u.File, u.Reason)
	}
	for _, note := range rep.Notes {
		fmt.Println(note)
	}
	// A patch path is only reported when the save landed: the working tree is the fix's only copy until then, so
	// naming a path that holds nothing would invite an agent to revert the source by hand and lose it.
	if rep.Patch != "" {
		fmt.Println("saved the candidate fix:", rep.Patch)
	}
	if len(rep.Restored) > 0 {
		fmt.Println("restored source files:", strings.Join(rep.Restored, ", "))
	}
	// Left is read from git status after the restore, never from the files the restore meant to change.
	if len(rep.Left) > 0 {
		fmt.Println("still changed:", strings.Join(rep.Left, ", "))
	}
	if err != nil {
		fmt.Println("tsp redcheck --falsify:", err)
		return 2
	}
	if len(rep.TestFiles) == 0 {
		fmt.Println("tsp redcheck --falsify: no test file was added or changed since HEAD, so no defect is pinned.")
		return 1
	}
	witnesses := 0
	for _, v := range rep.Verdicts {
		if v.Verdict == bench.FalsifyWitness {
			witnesses++
		}
	}
	if witnesses == 0 {
		fmt.Println("no test is a witness: none is red on HEAD's code and green with the candidate fix.")
		return 1
	}
	fmt.Printf("%d witness(es): only tests named witness are evidence of a defect.\n", witnesses)
	return 0
}
