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
	"strings"
	"time"

	"github.com/alesierraalta/tsp/internal/matrix"
)

func runMatrix(args []string) int {
	fs := flag.NewFlagSet("matrix", flag.ContinueOnError)
	cwd := fs.String("cwd", "", "project the suite runs in (default: current directory)")
	suite := fs.String("suite", "", "the check to run in every environment, as one shell command")
	var envFlags repeated
	fs.Var(&envFlags, "env", "an environment, name=path:<bin dir> or name=docker:<image>; repeatable (default: \"environments\" in .tsp.json)")
	timeout := fs.Duration("timeout", 10*time.Minute, "time limit for the suite in one environment")
	asJSON := fs.Bool("json", false, "print the report as JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	dir := *cwd
	if dir == "" {
		dir = "."
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "matrix:", err)
		return 2
	}
	if strings.TrimSpace(*suite) == "" {
		fmt.Fprintln(os.Stderr, "matrix: --suite names the check to run in every environment")
		return 2
	}
	var envs []matrix.Env
	for _, v := range envFlags {
		env, err := matrix.ParseEnv(v)
		if err != nil {
			fmt.Fprintln(os.Stderr, "matrix:", err)
			return 2
		}
		envs = append(envs, env)
	}
	if len(envs) == 0 {
		if envs, err = matrix.DeclaredEnvironments(abs); err != nil {
			fmt.Fprintln(os.Stderr, "matrix:", err)
			return 2
		}
	}
	if len(envs) == 0 {
		fmt.Fprintln(os.Stderr, "matrix: unavailable: no environment declared (pass --env or set \"environments\" in .tsp.json)")
		return 2
	}
	decl := matrix.Declared(abs)
	// The runtime a path environment must hold itself: the declared one, else the program the suite starts.
	tool := decl.Runtime
	if tool == "" {
		tool = strings.Fields(*suite)[0]
	}
	report := matrix.Run(envs, decl, matrix.Runner{
		Probe: func(env matrix.Env, runtime string) (string, error) { return probeRuntime(abs, env, runtime, tool) },
		Run:   func(env matrix.Env) (bool, string, error) { return runInEnv(abs, env, *suite, tool, *timeout) },
	})
	if *asJSON {
		out, _ := json.MarshalIndent(report, "", "  ")
		if code := writeJSONDocument("matrix", os.Stdout, out); code != 0 {
			return code
		}
	} else {
		if report.Declared != "" {
			fmt.Println("declared:", report.Declared)
		}
		for _, row := range report.Rows {
			line := fmt.Sprintf("%-16s %-14s %s", row.Env, row.Runtime, row.Verdict)
			if row.Detail != "" {
				line += ": " + strings.ReplaceAll(row.Detail, "\n", " ⏎ ")
			}
			fmt.Println(line)
		}
		fmt.Println("matrix:", report.Matrix)
	}
	return matrix.Exit(report)
}

// probeRuntime asks an environment which version of the declared runtime it provides.
func probeRuntime(dir string, env matrix.Env, runtime, tool string) (string, error) {
	command := runtime + " --version"
	if runtime == "go" {
		command = "go env GOVERSION"
	}
	ok, out, err := runInEnv(dir, env, command, tool, time.Minute)
	if err != nil {
		return "", err
	}
	version := strings.TrimSpace(out)
	if !ok || version == "" {
		return "", fmt.Errorf("the environment provides no %s: %s", runtime, strings.TrimSpace(out))
	}
	return version, nil
}

// runInEnv runs one shell command in an environment. A path environment prepends its bin directory to PATH and runs
// in the project, and it must hold tool itself: a directory without it would fall through PATH to the operator's own
// runtime and report a run that never happened in this environment. A docker environment runs in a container without network, with the project mounted read-only, so
// no environment changes the operator's toolchain or tree. An environment that cannot be provisioned, a shell that
// cannot find the command (126, 127), and a run cut off by the deadline produce no verdict.
func runInEnv(dir string, env matrix.Env, command, tool string, timeout time.Duration) (bool, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var cmd *exec.Cmd
	switch {
	case strings.HasPrefix(env.Spec, "path:"):
		bin := strings.TrimPrefix(env.Spec, "path:")
		if st, err := os.Stat(bin); err != nil || !st.IsDir() {
			return false, "", fmt.Errorf("the bin directory %s is missing", bin)
		}
		if st, err := os.Stat(filepath.Join(bin, tool)); err != nil || st.IsDir() || st.Mode()&0o111 == 0 {
			return false, "", fmt.Errorf("the bin directory %s holds no %s, so the run would use the operator's own", bin, tool)
		}
		// pi-lens-ignore: go-command-injection -- running the operator's own suite in each environment is this function's purpose
		cmd = exec.CommandContext(ctx, "sh", "-c", command)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	case strings.HasPrefix(env.Spec, "docker:"):
		docker, err := exec.LookPath("docker")
		if err != nil {
			return false, "", errors.New("docker is not installed, so the image cannot be provisioned")
		}
		image := strings.TrimPrefix(env.Spec, "docker:")
		// pi-lens-ignore: go-command-injection -- the operator's suite runs inside the container; every docker argument is passed separately
		cmd = exec.CommandContext(ctx, docker, "run", "--rm", "--network", "none", "-v", dir+":/w:ro", "-w", "/w", image, "sh", "-c", command)
	default:
		return false, "", fmt.Errorf("unknown environment %q", env.Spec)
	}
	processGroup(cmd)
	cmd.WaitDelay = waitDelayAfterKill
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	defer killGroup(cmd)
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return false, out.String(), fmt.Errorf("no result within %s", timeout)
	case errors.As(err, &exit) && (exit.ExitCode() == 126 || exit.ExitCode() == 127):
		return false, out.String(), fmt.Errorf("the environment could not run %q (exit %d): %s", command, exit.ExitCode(), strings.TrimSpace(out.String()))
	case errors.As(err, &exit):
		return false, out.String(), nil
	case err != nil && !errors.Is(err, exec.ErrWaitDelay):
		return false, out.String(), err
	}
	return true, out.String(), nil
}
