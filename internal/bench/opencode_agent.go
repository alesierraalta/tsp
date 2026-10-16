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
	"strings"
	"time"
)

// RunnerOpenCode spawns OpenCode 2 (`opencode2`), the second harness a skill is measured on.
const RunnerOpenCode = "opencode"

// OpenCodeBin is the OpenCode 2 executable; the 1.x CLI is a different program with another stream format.
const OpenCodeBin = "opencode2"

// The files an isolated OpenCode run copies from the operator: the login file, the database whose credential
// table holds the logins OpenCode 2 actually reads, and the models cache that maps a model id to a provider.
const (
	OpenCodeAuthFile   = "auth.json"
	OpenCodeDBFile     = "opencode.db"
	OpenCodeModelsFile = "models.json"
)

// openCodeKeptTables are the only rows a run's fresh database carries over: the credentials, and the migration
// state that keeps OpenCode from migrating over the schema the copy already has. Sessions, messages and
// projects are the operator's history and never reach a run.
var openCodeKeptTables = []string{"__drizzle_migrations", "migration", "credential"}

// openCodeCatalogKey is the one kv row a run carries: OpenCode 2 keeps the public models catalog there, not in
// models.json, and without it a fresh database cannot route any model (provider.no-route). Every other kv row
// is the operator's state.
const openCodeCatalogKey = "models-dev:catalog"

// openCodeAgent spawns OpenCode 2 non-interactively in the workspace and reads its JSON event stream.
func openCodeAgent(ctx context.Context, ws string, key Key, opts Options) (AgentResult, error) {
	cmd := exec.CommandContext(ctx, OpenCodeBin, openCodeArgs(key, opts)...)
	cmd.Dir = ws
	cmd.Env = inWorkspace(openCodeEnv(os.Environ(), opts.ConfigDir, opts.BinDir), ws)
	cmd.Stdin = strings.NewReader("")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	started := time.Now()
	err := cmd.Run()
	ar := ParseOpenCodeStream(bytes.NewReader(out.Bytes()))
	ar.DurationMS = time.Since(started).Milliseconds()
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
			return ar, fmt.Errorf("opencode: %v: %s", err, tail(errb.String(), 500))
		}
	}
	return ar, nil
}

// openCodeArgs runs one message without a terminal: a private server so concurrent runs never share state,
// tool calls approved without a prompt a batch run could never answer, and the event stream as JSON.
func openCodeArgs(key Key, opts Options) []string {
	args := []string{"run", "--standalone", "--auto", "--format", "json"}
	if opts.Model != "" {
		args = append(args, "-m", opts.Model)
	}
	return append(args, agentPrompt(key, opts))
}

// openCodeEnv points HOME and every XDG home directory at the config's own home: OpenCode reads its config,
// skills, plugins and MCP servers from XDG_CONFIG_HOME and its logins and sessions from XDG_DATA_HOME, so an
// inherited XDG variable would hand the operator's setup to the run whatever HOME says.
func openCodeEnv(base []string, cfgDir, binDir string) []string {
	// OPENCODE_CONFIG* would load the operator's config file or directory whatever XDG says.
	for _, key := range []string{"OPENCODE_CONFIG", "OPENCODE_CONFIG_DIR", "OPENCODE_CONFIG_CONTENT", "OPENCODE_DISABLE_AUTOUPDATE"} {
		base = withoutKey(base, key)
	}
	env := isolateHome(agentEnvWith(base, "OPENCODE_CONFIG_DIR", "", binDir), cfgDir)
	if env == nil {
		env = append([]string(nil), base...)
	}
	if cfgDir != "" {
		home := filepath.Join(cfgDir, IsolatedHomeDir)
		env = append(env,
			"XDG_CONFIG_HOME="+filepath.Join(home, ".config"),
			"XDG_DATA_HOME="+filepath.Join(home, ".local", "share"),
			"XDG_STATE_HOME="+filepath.Join(home, ".local", "state"),
			"XDG_CACHE_HOME="+filepath.Join(home, ".cache"))
	}
	// No update check mid-measurement: a run must not depend on the network or change the binary under test.
	return append(env, "OPENCODE_DISABLE_AUTOUPDATE=1")
}

func withoutKey(env []string, key string) []string {
	out := env[:0:0]
	for _, e := range env {
		if !strings.HasPrefix(e, key+"=") {
			out = append(out, e)
		}
	}
	return out
}

// openCodeEvent is the subset of OpenCode 2's `run --format json` events a bench run needs.
type openCodeEvent struct {
	Type      string `json:"type"`
	SessionID string `json:"sessionID"`
	Part      struct {
		Text string  `json:"text"`
		Cost float64 `json:"cost"`
	} `json:"part"`
	Error struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

// ParseOpenCodeStream reads OpenCode 2's event stream into the AgentResult the other parsers fill. A step is one
// model response, the unit a Pi turn counts; the last text part is the answer; every finished step's cost adds
// up. An error event, or a stream that never started a step, is a run that failed.
func ParseOpenCodeStream(r io.Reader) AgentResult {
	var out AgentResult
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1024*1024), 64*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var ev openCodeEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		if out.SessionID == "" && ev.SessionID != "" {
			out.SessionID = ev.SessionID
		}
		switch ev.Type {
		case "step_start":
			out.Turns++
		case "step_finish":
			out.CostUSD += ev.Part.Cost
		case "text":
			if text := strings.TrimSpace(ev.Part.Text); text != "" {
				out.Result = text
			}
		case "error":
			out.IsError = true
			out.ErrorText = strings.TrimSpace(ev.Error.Message)
			if out.ErrorText == "" {
				out.ErrorText = strings.TrimSpace(ev.Error.Type)
			}
		}
	}
	if out.Turns == 0 && !out.IsError {
		out.IsError, out.ErrorText = true, "opencode stream ended before any step started"
	}
	return out
}

// WriteOpenCodeConfig builds an isolated OpenCode home in dir: the operator's login file and models cache, a
// fresh database carrying only their credentials, and — for the skill arm — the embedded skills where OpenCode
// discovers skills. dataFrom and cacheFrom are the operator's OpenCode data and cache directories.
func WriteOpenCodeConfig(dir, dataFrom, cacheFrom string, skills bool) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := writeIsolatedHome(dir); err != nil {
		return err
	}
	home := filepath.Join(dir, IsolatedHomeDir)
	data := filepath.Join(home, ".local", "share", "opencode")
	cache := filepath.Join(home, ".cache", "opencode")
	for _, d := range []string{data, cache} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	// Copied, never linked: a token refresh writes into this throwaway copy, not the operator's login.
	if err := copyFile(filepath.Join(dataFrom, OpenCodeAuthFile), filepath.Join(data, OpenCodeAuthFile)); err != nil {
		return err
	}
	if err := copyFile(filepath.Join(cacheFrom, OpenCodeModelsFile), filepath.Join(cache, OpenCodeModelsFile)); err != nil {
		return err
	}
	if err := seedOpenCodeDB(filepath.Join(dataFrom, OpenCodeDBFile), filepath.Join(data, OpenCodeDBFile)); err != nil {
		return err
	}
	if !skills {
		return nil
	}
	cfg := filepath.Join(home, ".config", "opencode")
	if err := writeEmbeddedSkills(cfg); err != nil {
		return err
	}
	return VerifyBenchSkills(cfg)
}

// seedOpenCodeDB creates dst with src's schema and copies only the kept tables' rows. It uses the sqlite3 CLI so
// the bench needs no database driver; a source without a database is a run that cannot log in, not a failure
// to build the config.
func seedOpenCodeDB(src, dst string) error {
	if _, err := os.Stat(src); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	schema, err := exec.Command("sqlite3", src,
		"SELECT sql || ';' FROM sqlite_master WHERE sql IS NOT NULL AND name NOT LIKE 'sqlite_%' ORDER BY type = 'table' DESC, rowid").Output()
	if err != nil {
		return fmt.Errorf("read opencode schema: %w", err)
	}
	var script strings.Builder
	script.WriteString("PRAGMA foreign_keys = OFF;\nBEGIN;\n")
	script.Write(schema)
	fmt.Fprintf(&script, "\nATTACH DATABASE '%s' AS operator;\n", strings.ReplaceAll(src, "'", "''"))
	tables, err := exec.Command("sqlite3", src, "SELECT name FROM sqlite_master WHERE type = 'table'").Output()
	if err != nil {
		return fmt.Errorf("list opencode tables: %w", err)
	}
	present := map[string]bool{}
	for _, name := range strings.Fields(string(tables)) {
		present[name] = true
	}
	for _, table := range openCodeKeptTables {
		if present[table] {
			fmt.Fprintf(&script, "INSERT INTO main.\"%s\" SELECT * FROM operator.\"%s\";\n", table, table)
		}
	}
	if present["kv"] {
		fmt.Fprintf(&script, "INSERT INTO main.kv SELECT * FROM operator.kv WHERE key = '%s';\n", openCodeCatalogKey)
	}
	script.WriteString("COMMIT;\nDETACH DATABASE operator;\n")
	_ = os.Remove(dst)
	cmd := exec.Command("sqlite3", dst)
	cmd.Stdin = strings.NewReader(script.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("seed opencode db: %v: %s", err, tail(string(out), 500))
	}
	return os.Chmod(dst, 0o600)
}

// DefaultOpenCodeDataDir and DefaultOpenCodeCacheDir are where OpenCode keeps the operator's logins and models
// cache; an isolated run copies its login from there.
func DefaultOpenCodeDataDir() string { return xdgDir("XDG_DATA_HOME", ".local", "share", "opencode") }

func DefaultOpenCodeCacheDir() string { return xdgDir("XDG_CACHE_HOME", ".cache", "opencode") }

func xdgDir(env string, fallback ...string) string {
	if dir := os.Getenv(env); dir != "" {
		return filepath.Join(dir, "opencode")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(append([]string{home}, fallback...)...)
}
