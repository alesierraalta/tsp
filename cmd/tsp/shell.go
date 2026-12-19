// tsp is a deterministic companion for the testing discipline: it installs the skills,
// wires the Stop hook that keeps them invoked, and reports what the environment can do.
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"

	"github.com/alesierraalta/tsp/internal/hookcmd"
	"io"
	"os/exec"
	"strings"
	"time"
)

// exitArtifact is what the CLI returns when its machine-readable output could not be written: the run

// runShell runs one admitted command through `sh -c`, so quoting, word splitting, and redirection
// behave the way the ledger's shell commands intend, and points both streams at one buffer so the
// observation is the single stream a row's digest is pinned against. This runs an arbitrary shell
// command, which is exactly why the dry run is the default: --execute is the operator's decision. The
// deadline is classified first, so a command killed by its own timeout is reported as a timeout and
// never as a generic command failure.
func runShell(ctx context.Context, dir, command string) (string, error) {
	// pi-lens-ignore: go-command-injection -- running the operator's command is this function's purpose, and the dry run is the default
	cmd := exec.CommandContext(ctx, "sh", "-c", command)
	cmd.Dir = dir
	processGroup(cmd)
	// A bytes.Buffer is served through an operating-system pipe whose copy finishes only at end of file, and
	// the deadline ends the shell, not a descendant that inherited the write end: without WaitDelay that
	// descendant keeps Run blocked past --timeout and no timeout line is ever printed.
	cmd.WaitDelay = waitDelayAfterKill
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err := cmd.Run()
	// The row is over, so what the shell left behind is reaped here rather than left running past it.
	defer killGroup(cmd)
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return buf.String(), fmt.Errorf("run %q: %w", command, context.DeadlineExceeded)
	}
	if errors.Is(err, exec.ErrWaitDelay) {
		return buf.String(), fmt.Errorf("run %q: the command left a process holding its output, so the row's one stream never closed: %w", command, err)
	}
	return buf.String(), err
}

// probeHook runs the wired Stop command the way Claude Code does, with an empty payload on
// stdin, and requires it to exit zero. Matching the command string proves nothing: a binary that
// needs a subcommand looks identical to one that does not. The command is read by the one splitter the
// rest of the tool reads commands with, so a command it cannot read is refused here instead of run as a
// fragment.
func probeHook(command string) error {
	fields, err := hookcmd.ShellWords(command)
	if err != nil || len(fields) == 0 {
		return fmt.Errorf("cannot read the wired command")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// nosemgrep: go.lang.security.audit.dangerous-exec-command.dangerous-exec-command -- the command is the one the host's own settings file wires
	cmd := exec.CommandContext(ctx, fields[0], fields[1:]...)
	cmd.Stdin = strings.NewReader("{}")
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	return cmd.Run()
}
