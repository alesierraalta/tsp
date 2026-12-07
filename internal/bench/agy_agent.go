package bench

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// agyAgent runs Antigravity headlessly in the workspace. It reports no price and has no
// turn-cap flag: MaxTurns and --max-cost-usd do not apply; the wall-clock timeout still does, and it ends the
// commands agy started too: they outlive agy otherwise, and one holding the output pipe keeps Run from returning.
func agyAgent(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
	cmd := exec.CommandContext(ctx, "agy", agyArgs(key, opts)...)
	cmd.Dir = ws
	cmd.Env = agyEnv(benchProcessEnv(ws, os.Environ()), opts.ConfigDir, opts.BinDir)
	boundProcessTree(cmd)
	cmd.Stdin = strings.NewReader("")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	started := time.Now()
	err := runBounded(cmd)
	ar := ParseAgyStream(bytes.NewReader(out.Bytes()))
	ar.OutsideWorkspacePaths = outsideWorkspacePaths(ws, ar.OutsideWorkspacePaths)
	if ar.DurationMS == 0 {
		ar.DurationMS = time.Since(started).Milliseconds()
	}
	ar.Raw = tail(out.String(), 64*1024) + "\n--- stderr ---\n" + tail(errb.String(), 4*1024)
	ar.Transcript = out.Bytes()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		ar.TimedOut = true
	}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			ar.ExitCode = ee.ExitCode()
		}
		if !ar.TimedOut {
			return ar, fmt.Errorf("agy: %v: %s", err, tail(errb.String(), 500))
		}
	}
	return ar, nil
}

func agyArgs(key Key, opts Options) []string {
	args := []string{"-p", agentPrompt(key, opts), "--output-format", "stream-json", "--dangerously-skip-permissions"}
	if opts.Model != "" {
		args = append(args, "--model", opts.Model)
	}
	return args
}

// ParseAgyStream counts completed tool actions, not num_turns (which counts user turns).
// The result status is authoritative: Antigravity can exit zero on authentication failure.
func ParseAgyStream(r io.Reader) AgentResult {
	var out AgentResult
	done := false
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1024*1024), 64*1024*1024)
	for sc.Scan() {
		var ev struct {
			Event          string `json:"event"`
			ConversationID string `json:"conversation_id"`
			Step           struct {
				State string `json:"state"`
				Type  string `json:"step_type"`
			} `json:"step_update"`
			Result struct {
				ConversationID string  `json:"conversation_id"`
				Status         string  `json:"status"`
				Response       string  `json:"response"`
				Error          string  `json:"error"`
				Duration       float64 `json:"duration_seconds"`
			} `json:"result"`
		}
		if json.Unmarshal(sc.Bytes(), &ev) != nil {
			continue
		}
		if out.SessionID == "" {
			out.SessionID = ev.ConversationID
		}
		switch ev.Event {
		case "step_update":
			if ev.Step.Type == "tool" && ev.Step.State == "DONE" {
				out.Turns++
				for _, p := range extractAbsPathsFromJSON(sc.Bytes()) {
					if !slices.Contains(out.OutsideWorkspacePaths, p) {
						out.OutsideWorkspacePaths = append(out.OutsideWorkspacePaths, p)
					}
				}
			}
		case "result":
			done = true
			if out.SessionID == "" {
				out.SessionID = ev.Result.ConversationID
			}
			out.Result = strings.TrimSpace(ev.Result.Response)
			out.DurationMS = int64(ev.Result.Duration * 1000)
			out.IsError = ev.Result.Status != "SUCCESS"
			out.ErrorText = ""
			if out.IsError {
				out.ErrorText = strings.TrimSpace(ev.Result.Error)
				if out.ErrorText == "" {
					out.ErrorText = "agy result did not succeed"
				}
			}
		}
	}
	if !done {
		out.IsError = true
		out.ErrorText = "agy stream ended without a result event"
	}
	if err := sc.Err(); err != nil {
		out.IsError = true
		out.ErrorText = "agy stream: " + err.Error()
	}
	return out
}

func extractAbsPathsFromJSON(raw []byte) []string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return nil
	}
	var paths []string
	var walk func(any)
	walk = func(node any) {
		switch x := node.(type) {
		case map[string]any:
			for k, val := range x {
				if k == "conversation_id" || k == "step_id" {
					continue
				}
				walk(val)
			}
		case []any:
			for _, val := range x {
				walk(val)
			}
		case string:
			for _, tok := range strings.Fields(x) {
				tok = strings.Trim(tok, `"'(),;`)
				if strings.HasPrefix(tok, "/") && len(tok) > 1 {
					paths = append(paths, tok)
				}
			}
		}
	}
	walk(v)
	return paths
}

func outsideWorkspacePaths(ws string, candidates []string) []string {
	if ws == "" || len(candidates) == 0 {
		return nil
	}
	wsAbs, err := filepath.Abs(ws)
	if err != nil {
		return nil
	}
	var out []string
	for _, p := range candidates {
		clean := filepath.Clean(p)
		rel, err := filepath.Rel(wsAbs, clean)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			if !slices.Contains(out, clean) {
				out = append(out, clean)
			}
		}
	}
	return out
}
