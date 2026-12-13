package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/alesierraalta/tsp/internal/plan"
	"github.com/alesierraalta/tsp/internal/replay"
)

// repeated collects a flag that may be given more than once.
type repeated []string

func (r *repeated) String() string     { return strings.Join(*r, ", ") }
func (r *repeated) Set(v string) error { *r = append(*r, v); return nil }

func runReplay(args []string) int {
	fs := flag.NewFlagSet("replay", flag.ContinueOnError)
	cwd := fs.String("cwd", "", "directory both versions run in (default: current directory)")
	recording := fs.String("recording", "", "recorded inputs, one JSON object per line (default: \"recording\" in .tsp.json)")
	before := fs.String("before", "", "command that runs the previous version; each input's args are appended")
	after := fs.String("after", "", "command that runs the changed version; each input's args are appended")
	intended := fs.String("intended", "", "file naming, one per line, the recorded inputs the requirement changes on purpose")
	var noise repeated
	fs.Var(&noise, "normalize", "Go regexp for instrument noise (a timestamp, an id) removed before comparing; repeatable")
	timeout := fs.Duration("timeout", time.Minute, "time limit for one version on one input")
	asJSON := fs.Bool("json", false, "print the verdicts as JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	dir := *cwd
	if dir == "" {
		dir = "."
	}
	if strings.TrimSpace(*before) == "" || strings.TrimSpace(*after) == "" {
		fmt.Fprintln(os.Stderr, "replay: --before and --after name the two versions to compare")
		return 2
	}
	source := *recording
	if source != "" {
		source = resolveFrom(dir, source)
	} else if declared, err := declaredRecording(dir); err != nil {
		fmt.Fprintln(os.Stderr, "replay:", err)
		return 2
	} else if declared != "" {
		// The project declares its own recording, so it is read from the project and nowhere else.
		source = declared
		if !filepath.IsAbs(source) {
			source = filepath.Join(dir, source)
		}
	}
	if source == "" {
		fmt.Fprintln(os.Stderr, "replay: unavailable: no recording source declared (pass --recording or set \"recording\" in .tsp.json)")
		return 2
	}
	entries, err := replay.Load(source)
	if errors.Is(err, os.ErrNotExist) && *recording != "" && !filepath.IsAbs(*recording) {
		fmt.Fprintf(os.Stderr, "replay: unavailable: no recording at %s or %s\n", filepath.Join(dir, *recording), *recording)
		return 2
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "replay: unavailable:", err)
		return 2
	}
	var patterns []*regexp.Regexp
	for _, n := range noise {
		re, err := regexp.Compile(n)
		if err != nil {
			fmt.Fprintf(os.Stderr, "replay: --normalize %q: %v\n", n, err)
			return 2
		}
		patterns = append(patterns, re)
	}
	names := map[string]bool{}
	if *intended != "" {
		if names, err = replay.LoadIntended(resolveFrom(dir, *intended)); err != nil {
			fmt.Fprintln(os.Stderr, "replay:", err)
			return 2
		}
	}
	commands := map[string]string{"before": *before, "after": *after}
	results, err := replay.Run(entries, func(version string, e replay.Entry) replay.Answer {
		return runVersion(dir, commands[version], e, *timeout)
	}, patterns, names)
	if err != nil {
		fmt.Fprintln(os.Stderr, "replay:", err)
		return 2
	}
	if *asJSON {
		out, _ := json.MarshalIndent(results, "", "  ")
		if code := writeJSONDocument("replay", os.Stdout, out); code != 0 {
			return code
		}
	} else {
		for _, r := range results {
			line := fmt.Sprintf("%-24s %s", r.Name, r.Verdict)
			if r.Detail != "" {
				line += ": " + r.Detail
			}
			fmt.Println(line)
		}
	}
	return replay.Exit(results)
}

// resolveFrom finds a file a command-line flag names: relative to dir, as it always was, or, only when nothing exists
// there, relative to where the command runs, which is how an operator in another directory writes it. Any other error
// under dir keeps the dir path, so the read reports it instead of silently using another file.
func resolveFrom(dir, path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	joined := filepath.Join(dir, path)
	if _, err := os.Stat(joined); errors.Is(err, os.ErrNotExist) {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return joined
}

// declaredRecording is the recording source the project declares, or "" when it declares none. It is read
// through the shared declaration reader, so the accepted names, the one-declaration rule and the unknown and
// repeated keys are the contract every other command obeys, and a recording that is not a string is refused
// by name instead of reading as "nothing declared".
func declaredRecording(dir string) (string, error) {
	var recording string
	if _, err := plan.DeclaredValue(dir, "recording", "a string", nil, &recording); err != nil {
		return "", err
	}
	return recording, nil
}

// runVersion runs one version's command on one recorded input through sh, the input's args passed as positional
// parameters so none of them is ever read as shell syntax. A shell that could not find or execute the command (126,
// 127), or a run cut off by the deadline, produced no answer.
func runVersion(dir, command string, e replay.Entry, timeout time.Duration) replay.Answer {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", append([]string{"-c", command + ` "$@"`, "sh"}, e.Args...)...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(e.Stdin)
	// The deadline ends the version's whole process group, and WaitDelay bounds the wait for pipes a descendant kept
	// open, so a version that left something running is reported as unanswered instead of holding the replay.
	processGroup(cmd)
	cmd.WaitDelay = waitDelayAfterKill
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	defer killGroup(cmd)
	a := replay.Answer{Stdout: stdout.String(), Stderr: stderr.String()}
	// ErrWaitDelay before the deadline means the version exited and a process it left behind kept the pipes open: the
	// version answered, so its exit status stands and the answer captured so far is compared.
	if errors.Is(err, exec.ErrWaitDelay) && ctx.Err() == nil && cmd.ProcessState != nil {
		err = nil
		if code := cmd.ProcessState.ExitCode(); code != 0 {
			a.Exit = code
		}
	}
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		a.Err = fmt.Errorf("no answer within %s", timeout)
	case errors.As(err, &exit) && (exit.ExitCode() == 126 || exit.ExitCode() == 127):
		a.Err = fmt.Errorf("%q could not be executed (exit %d): %s", command, exit.ExitCode(), strings.TrimSpace(stderr.String()))
	case errors.As(err, &exit):
		a.Exit = exit.ExitCode()
	case err != nil:
		a.Err = err
	}
	return a
}
