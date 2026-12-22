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
	// The run's own temporary tree, beside its workspace: the global temp root holds other runs' workspaces and
	// configs, so a path under it cannot be treated as the run reading itself.
	tmp := runTempDir(ws)
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		tmp = ""
	}
	cmd := exec.CommandContext(ctx, "agy", agyArgs(key, opts)...)
	cmd.Dir = ws
	cmd.Env = withTmpDir(agyEnv(benchProcessEnv(ws, os.Environ()), opts.ConfigDir, opts.BinDir), tmp)
	boundProcessTree(cmd)
	cmd.Stdin = strings.NewReader("")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	started := time.Now()
	resources, err := runBoundedMeasured(cmd)
	ar := parseAgyStream(bytes.NewReader(out.Bytes()), runnerSkillScope(RunnerAgy, ws, opts.ConfigDir))
	ar.Resources = resources
	ar.OutsideWorkspacePaths = outsideWorkspacePaths(ws, ar.OutsideWorkspacePaths, agyOwnedRoots(opts, tmp)...)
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
	return parseAgyStream(r, skillScope{})
}

func parseAgyStream(r io.Reader, scope skillScope) AgentResult {
	var out AgentResult
	reads := newSkillReadTracker(scope)
	done := false
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1024*1024), 64*1024*1024)
	for sc.Scan() {
		var ev struct {
			Event          string `json:"event"`
			ConversationID string `json:"conversation_id"`
			Step           struct {
				State    string          `json:"state"`
				Type     string          `json:"step_type"`
				ToolName string          `json:"tool_name"`
				Args     json.RawMessage `json:"args"`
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
		case "init":
			reads.markRecognized()
		case "step_update":
			reads.markRecognized()
			out.Profile.recordToolCalls()
			if ev.Step.Type == "tool" && ev.Step.State == "DONE" {
				out.Turns++
				reads.addToolCall(ev.Step.ToolName, ev.Step.Args)
				out.Profile.recordToolCall(ev.Step.ToolName)
				for _, p := range extractPathCandidates(ev.Step.Args) {
					if !slices.Contains(out.OutsideWorkspacePaths, p) {
						out.OutsideWorkspacePaths = append(out.OutsideWorkspacePaths, p)
					}
				}
			}
		case "result":
			reads.markRecognized()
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
	out.SkillReads = reads.result(sc.Err())
	return out
}

// extractPathCandidates reads every path a tool call's arguments name, in any form a command writes one: a bare
// absolute argument, --flag=/abs, KEY=/abs, a ~ or $HOME spelling of the operator's home, or a relative path
// (resolved against the workspace by the caller). Only the arguments are read: a thought or a command's own output
// is prose, and treating it as a read turns an intention or an error message into a finding.
func extractPathCandidates(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return nil
	}
	var paths []string
	add := func(p string) {
		if p != "" && !slices.Contains(paths, p) {
			paths = append(paths, p)
		}
	}
	var walk func(any)
	walk = func(node any) {
		switch x := node.(type) {
		case map[string]any:
			for _, val := range x {
				walk(val)
			}
		case []any:
			for _, val := range x {
				walk(val)
			}
		case string:
			for _, tok := range strings.Fields(x) {
				add(candidatePath(tok))
			}
		}
	}
	walk(v)
	return paths
}

// candidatePath is one token of a command read as a path, or "": punctuation is trimmed, a KEY=value or --flag=value
// token contributes its value, and a home spelling is expanded before the path is judged.
func candidatePath(tok string) string {
	tok = strings.Trim(tok, "\"'(),;`")
	if i := strings.IndexByte(tok, '='); i >= 0 {
		tok = tok[i+1:]
	}
	tok = strings.Trim(tok, "\"'(),;`")
	tok = expandOperatorHome(tok)
	switch {
	case strings.HasPrefix(tok, "/") && len(tok) > 1:
		return tok
	case strings.Contains(tok, "/") || strings.HasPrefix(tok, "."):
		// A relative token is resolved against the workspace; tokens with no separator cannot escape it.
		return tok
	}
	return ""
}

// expandOperatorHome replaces a leading ~, $HOME or ${HOME} with the home the bench process runs under. agy expands
// them itself when it runs a command, so a path spelled this way reaches the operator's credential even though the
// text carries no absolute path — and it is the operator's home, never the isolated HOME the run was handed.
func expandOperatorHome(tok string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return tok
	}
	for _, prefix := range []string{"~/", "${HOME}/", "$HOME/"} {
		if strings.HasPrefix(tok, prefix) {
			return filepath.Join(home, strings.TrimPrefix(tok, prefix))
		}
	}
	if tok == "~" || tok == "${HOME}" || tok == "$HOME" {
		return home
	}
	return tok
}

// agyOwnedRoots are the trees a run owns besides its workspace: the throwaway config it was handed (holding its own
// HOME), its own temporary tree, and the bench binary directory it is told to call. A path under one of them is the
// run reading itself, not the operator's state. The shared temp root is not among them: sibling runs, other cases'
// configs and the machine's own files live there.
func agyOwnedRoots(opts Options, tmp string) []string {
	roots := []string{tmp}
	if opts.ConfigDir != "" {
		roots = append(roots, opts.ConfigDir)
	}
	if opts.BinDir != "" {
		roots = append(roots, opts.BinDir)
	}
	return roots
}

// runTempDir is the temporary tree a run owns, beside its workspace.
func runTempDir(ws string) string {
	if ws == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(ws), tmpDirName)
}

// outsideWorkspacePaths names the candidates that resolve outside the workspace and every root the run owns. A
// relative candidate is resolved against the workspace, and every path is judged by where it lands after its
// symlinks are followed: a workspace link that points outside is outside, an outside link into the workspace is not.
func outsideWorkspacePaths(ws string, candidates []string, allowed ...string) []string {
	if ws == "" || len(candidates) == 0 {
		return nil
	}
	wsAbs, err := filepath.Abs(ws)
	if err != nil {
		return nil
	}
	roots := []string{resolveExistingPath(wsAbs)}
	for _, a := range allowed {
		if a == "" {
			continue
		}
		if abs, err := filepath.Abs(a); err == nil {
			roots = append(roots, resolveExistingPath(abs))
		}
	}
	var out []string
	for _, p := range candidates {
		abs := p
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(wsAbs, p)
		}
		abs = filepath.Clean(abs)
		resolved := resolveExistingPath(abs)
		inside := false
		for _, root := range roots {
			if rel, err := filepath.Rel(root, resolved); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				inside = true
				break
			}
		}
		if !inside && !slices.Contains(out, abs) {
			out = append(out, abs)
		}
	}
	return out
}

// resolveExistingPath follows the symlinks a path has: the whole path when it exists, else its deepest existing ancestor
// rejoined with the part that does not, so a path inside a link is judged by where the link lands.
func resolveExistingPath(p string) string {
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return resolved
	}
	dir, base := filepath.Dir(p), filepath.Base(p)
	if dir == p {
		return p
	}
	return filepath.Join(resolveExistingPath(dir), base)
}
