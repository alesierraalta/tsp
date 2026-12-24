package bench

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/alesierraalta/tsp/internal/assets"
	"github.com/alesierraalta/tsp/internal/feature"
	"github.com/alesierraalta/tsp/internal/manifest"
	"github.com/alesierraalta/tsp/internal/mode"
	"github.com/alesierraalta/tsp/internal/state"
)

// CredentialsFile is the only piece of the operator's configuration a benchmark run needs: the
// agent cannot log in without it.
const CredentialsFile = ".credentials.json"

// PiAuthFile and PiModelsStoreFile are the Pi equivalent: without them an agent dir built from
// scratch starts with no provider credentials at all, and every case fails before the model runs.
const (
	PiAuthFile        = "auth.json"
	PiModelsStoreFile = "models-store.json"
)

// WriteBenchConfig builds a Claude configuration directory holding the skill under test and
// nothing else. A benchmark case must measure the testing skills, not the operator's global
// instructions, memory protocol, or MCP servers, which cost turns and vary between machines.
func WriteBenchConfig(dir, credentialsFrom string) error {
	if err := writeEmbeddedSkills(dir); err != nil {
		return err
	}
	// Claude Code also reads skills and instructions from HOME (~/.claude/skills, ~/.claude/CLAUDE.md) whatever
	// CLAUDE_CONFIG_DIR says, so the run gets an empty HOME of its own (#390).
	if err := os.MkdirAll(filepath.Join(dir, IsolatedHomeDir), 0o700); err != nil {
		return err
	}
	settings, err := json.MarshalIndent(map[string]any{"includeCoAuthoredBy": false}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), append(settings, '\n'), 0o644); err != nil {
		return err
	}
	// Copied, never linked: a refresh writes into this throwaway copy, so a failed refresh cannot
	// empty the operator's login the way it did when the two paths were the same file. F25.
	src := filepath.Join(credentialsFrom, CredentialsFile)
	if err := copyFile(src, filepath.Join(dir, CredentialsFile)); err != nil {
		return err
	}
	return VerifyBenchSkills(dir)
}

// WriteBenchPiConfig builds the Pi equivalent of WriteBenchConfig in the same directory: the
// skill under test and a settings.json that loads nothing else. Pi derives its package root, and
// therefore the operator's extensions, memory protocol, and MCP servers, from the agent dir the
// run owns, and PI_CODING_AGENT_DIR is what points it there.
func WriteBenchPiConfig(dir, configFrom string) error {
	return writeIsolatedPiConfig(dir, configFrom, BenchSkill)
}

// WriteBenchAllPiConfig is WriteBenchPiConfig with every embedded skill, so a skill that routes a surface to a
// sibling can load it. Everything else is isolated exactly as in the bench config.
func WriteBenchAllPiConfig(dir, configFrom string) error {
	return writeIsolatedPiConfig(dir, configFrom, AllSkills)
}

// PiExtensionComponent is the component id `tsp sync --hosts pi` installs the adapter under, and
// PiExtensionFile is the path Pi loads an extension from inside an agent dir: the synchronizer writes
// <managed root>/<component>/index.ts, and Pi's managed root is <agent dir>/extensions.
const PiExtensionComponent = "tpp"

// PiExtensionFile names the installed tsp extension inside an agent directory.
func PiExtensionFile(agentDir string) string {
	return filepath.Join(agentDir, "extensions", PiExtensionComponent, "index.ts")
}

// productExtensionData reads one embedded extension file through the same seam the manifest hashes.
func productExtensionData(file manifest.File) ([]byte, error) {
	source, rel, err := assets.Tree(file.Source)
	if err != nil {
		return nil, err
	}
	data, err := fs.ReadFile(source, rel)
	if err != nil {
		return nil, fmt.Errorf("read embedded extension %q: %w", file.Source, err)
	}
	return data, nil
}

func productExtensionPath(dir string, file manifest.File) string {
	return filepath.Join(dir, "extensions", PiExtensionComponent, filepath.FromSlash(file.Rel))
}

// WriteBenchProductPiConfig builds the product arm's configuration: the bench config — the skill under test
// and nothing else the operator keeps — plus every file of the tsp Pi extension installed as `tsp sync
// --hosts pi` installs it, byte for byte and at the same paths. The arm measures the product a user runs,
// so the extension that enforces the skill's late steps has to be loaded by it.
func WriteBenchProductPiConfig(dir, configFrom string) error {
	if err := writeIsolatedPiConfig(dir, configFrom, BenchSkill); err != nil {
		return err
	}
	if err := writeProductExtension(dir); err != nil {
		return err
	}
	return VerifyProductExtension(dir)
}

// writeProductExtension materializes every embedded extension file at the paths the manifest installs. The bytes
// and destinations are the manifest's, so the arm loads what a user's install loads rather than a copy that drifted.
func writeProductExtension(dir string) error {
	files, err := manifest.ComponentFiles(PiExtensionComponent)
	if err != nil {
		return err
	}
	for _, file := range files {
		data, err := productExtensionData(file)
		if err != nil {
			return err
		}
		target := productExtensionPath(dir, file)
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// VerifyProductExtension refuses a product config whose extension files are missing or differ from the embedded
// bytes: an arm that silently dropped the extension or one of its modules would measure the wrong thing.
func VerifyProductExtension(dir string) error {
	files, err := manifest.ComponentFiles(PiExtensionComponent)
	if err != nil {
		return err
	}
	for _, file := range files {
		want, err := productExtensionData(file)
		if err != nil {
			return err
		}
		target := productExtensionPath(dir, file)
		got, err := os.ReadFile(target)
		if err != nil {
			return fmt.Errorf("missing tsp extension at %s: %w", target, err)
		}
		if !bytes.Equal(got, want) {
			return fmt.Errorf("tsp extension at %s differs from the embedded bytes", target)
		}
	}
	return nil
}

func writeIsolatedPiConfig(dir, configFrom, root string) error {
	if err := writeSkillTree(dir, root); err != nil {
		return err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	// Absolute: the path must resolve to this directory whatever base the agent dir implies.
	if err := writePiConfig(dir, configFrom, []string{filepath.Join(abs, "skills")}); err != nil {
		return err
	}
	return verifySkillTree(dir, root)
}

// writePiConfig writes the settings an isolated Pi run loads, copies the operator's login, and gives the
// run its own empty home: Pi discovers ~/.agents/skills whatever its settings say, so the operator's own
// skills are only out of the measurement when HOME is not the operator's.
func writePiConfig(dir, configFrom string, skills []string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// A rerun into the same directory must not keep an extension an earlier build wrote: the product arm writes
	// its own, and every other mode loads none.
	if err := os.RemoveAll(filepath.Join(dir, "extensions")); err != nil {
		return err
	}
	settings, err := json.MarshalIndent(map[string]any{
		"skills": skills,
		// Empty: the operator's packages bring their own skills, extensions, and MCP servers, which
		// would cost turns and differ between machines.
		"packages": []string{},
		// Pinned to its current default. A batch run never types /skill:name, but pinning the value
		// means a future default flip cannot quietly change what a case loads.
		"enableSkillCommands": true,
		// Non-interactive runs never see the trust prompt and fall back to this setting; asking is
		// impossible in a batch run, and trusting would load whatever the fixture happens to carry.
		"defaultProjectTrust": "never",
		// No version ping or install telemetry: the run must not depend on the network being up.
		"enableInstallTelemetry": false,
		// The bench owns the retry policy (--retries, --retry-delay); an agent-level retry would add
		// turns and cost that no case asked for.
		"retry": map[string]any{"enabled": false},
	}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), append(settings, '\n'), 0o644); err != nil {
		return err
	}
	// Copied, never linked. A symlink makes the operator's token the working file: a refresh that
	// fails writes the empty token state straight through the link. That is finding F25 in
	// docs/testing/test-plan.md, where a failed refresh logged the operator out of Claude Code
	// everywhere. A copy means a failed refresh can only empty the copy this run throws away.
	for _, name := range []string{PiAuthFile, PiModelsStoreFile} {
		if err := copyFile(filepath.Join(configFrom, name), filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	return writeIsolatedHome(dir)
}

// WriteNoneConfig builds the bare-agent configuration for a runner: the operator's login and an empty
// home, and nothing that could instruct the agent — no skill, no AGENTS.md, no user config or rules. It
// is the baseline a skill is measured against.
func WriteNoneConfig(dir, runner, configFrom string) error {
	switch runner {
	case RunnerAgy:
		return writeAgyConfig(dir, configFrom, false)
	case RunnerPi, RunnerReview:
		// A reviewer runs on Pi's runtime with no skill: the arm measures reviewing, so it is set up like a bare Pi
		// run and told apart only by its prompt (#410).
		return writePiConfig(dir, configFrom, []string{})
	case RunnerCodex:
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		if err := copyFile(filepath.Join(configFrom, CodexAuthFile), filepath.Join(dir, CodexAuthFile)); err != nil {
			return err
		}
		return writeIsolatedHome(dir)
	case RunnerClaude:
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		if err := writeIsolatedHome(dir); err != nil {
			return err
		}
		settings, err := json.MarshalIndent(map[string]any{"includeCoAuthoredBy": false}, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, "settings.json"), append(settings, '\n'), 0o644); err != nil {
			return err
		}
		return copyFile(filepath.Join(configFrom, CredentialsFile), filepath.Join(dir, CredentialsFile))
	default:
		return fmt.Errorf("runner %q has no bare configuration; use %s, %s, %s, %s or %s", runner, RunnerPi, RunnerCodex, RunnerAgy, RunnerClaude, RunnerReview)
	}
}

// writeIsolatedHome replaces dir's home with an empty one, so a rerun into the same config starts clean.
func writeIsolatedHome(dir string) error {
	home := filepath.Join(dir, IsolatedHomeDir)
	if err := os.RemoveAll(home); err != nil {
		return err
	}
	return os.MkdirAll(home, 0o700)
}

// copyFile copies src to dst with owner-only permissions and does nothing when src is absent: a
// source without credentials is not a failure to build the config, it is a run that cannot log in.
func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	_ = os.Remove(dst)
	return os.WriteFile(dst, data, 0o600)
}

// BenchSkill is the skill a reading measures. A throwaway config carries it alone: the other embedded skills
// would ride every turn as catalog entries and change what the measurement costs.
const BenchSkill = "test-strategy"

// writeEmbeddedSkills materializes the embedded skill under test (BenchSkill) under dir/skills. Both runners write the
// same bytes, so a case measures the same skill content whichever agent runs it.
func writeEmbeddedSkills(dir string) error { return writeSkillTree(dir, BenchSkill) }

// AllSkills is the skill root that selects every embedded skill, for configs that let the skill under test load
// the siblings it routes to.
const AllSkills = "."

// writeSkillTree materializes the embedded skills under root ("." for all of them) under dir/skills.
func writeSkillTree(dir, root string) error {
	skills := filepath.Join(dir, "skills")
	if err := os.RemoveAll(skills); err != nil {
		return err
	}
	return fs.WalkDir(assets.Skills(), root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		target := filepath.Join(skills, filepath.FromSlash(p))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := fs.ReadFile(assets.Skills(), p)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}

// ClaudeConfigEnv and PiConfigEnv are the variables each runner reads to find its config
// directory: the Claude CLI config dir, and the Pi agent dir.
const (
	ClaudeConfigEnv = "CLAUDE_CONFIG_DIR"
	PiConfigEnv     = "PI_CODING_AGENT_DIR"
	CodexConfigEnv  = "CODEX_HOME"
)

// CodexAuthFile is the login a bare codex run copies; IsolatedHomeDir is the empty HOME an isolated
// config gives its agent; agentConfigDir is the per-run copy a run keeps beside its workspace.
const (
	CodexAuthFile   = "auth.json"
	IsolatedHomeDir = "home"
	agentConfigDir  = "agent-config"
	// tmpDirName is the run's own temporary tree, beside its workspace: TMPDIR points at it for the agent, and it
	// is removed with the run.
	tmpDirName = "tmp"
)

// benchProcessEnv is the inherited base for every process a bench run starts: a fixture or catch
// suite, or one of the agents (#481). Git stops climbing at each named directory, so neither the
// workspace nor a suite's TMPDIR can discover a repository the operator keeps above them. Both are
// named because a suite's own tests use t.TempDir, which is under TMPDIR, not under the workspace.
// An inherited ceiling is replaced: a run must not inherit a directory that hides its own workspace.
func benchProcessEnv(dir string, base []string) []string {
	var parts []string
	seen := map[string]bool{}
	for _, p := range []string{filepath.Dir(dir), os.TempDir()} {
		abs, err := filepath.Abs(p)
		if err != nil || abs == "" || seen[abs] {
			continue
		}
		seen[abs] = true
		parts = append(parts, abs)
	}
	out := make([]string, 0, len(base)+1)
	for _, e := range base {
		if strings.HasPrefix(e, "GIT_CEILING_DIRECTORIES=") {
			continue
		}
		out = append(out, e)
	}
	if len(parts) > 0 {
		out = append(out, "GIT_CEILING_DIRECTORIES="+strings.Join(parts, string(os.PathListSeparator)))
	}
	return out
}

// benchGitEnv is benchProcessEnv with the inherited git variables that name a repository dropped: the environment
// of every bench process that runs git — the scaffold's own commands and the fixture suite (#610). A bench started
// from a shell that exported GIT_DIR would otherwise write into that shell's repository, and a suite started from
// it would read and write there instead of in its own workspace (#501).
func benchGitEnv(dir string) []string {
	return benchProcessEnv(dir, withoutGitRepoVars(os.Environ()))
}

// agentEnv returns the environment for the agent process: CLAUDE_CONFIG_DIR set to cfgDir,
// replacing any inherited value, and binDir first on PATH so the flow finds the binary under
// test. Empty cfgDir and binDir mean "inherit unchanged".
func agentEnv(base []string, cfgDir, binDir string) []string {
	return isolateHome(agentEnvWith(base, ClaudeConfigEnv, cfgDir, binDir), cfgDir)
}

// piEnv is the same contract for Pi: PI_CODING_AGENT_DIR is the agent directory it loads settings,
// credentials, and packages from (docs/environment-variables.md), so a throwaway config dir is
// what keeps the operator's own configuration out of the measurement. It also drops the variables a
// Gentle parent session exports: the agent is a fresh user session, not a delegated child, and the
// arm — never the operator's shell — decides whether the harness is declared.
func piEnv(base []string, cfgDir, binDir string) []string {
	return isolateHome(agentEnvWith(withoutGentleSession(base), PiConfigEnv, cfgDir, binDir), cfgDir)
}

// GentleChildEnv marks a delegated pi-agents child session: the extension answers none of its offers there,
// because a child has nobody to answer for it. A bench run is never a child, so it never inherits the mark.
const GentleChildEnv = "GENTLE_PI_AGENTS_CHILD"

// LegacyGentleObservationEnv is the pre-rename observation the shipped extension still sends to its children;
// inheriting it would declare a harness the run never ran in.
const LegacyGentleObservationEnv = "TPP_GENTLE_OBSERVATION"

// withoutGentleSession removes the Gentle session variables from an inherited environment. GENTLE_PI_AGENTS_CHILD=1
// left in place silently disables the tsp extension (it reads every run as a delegated child), and an inherited
// observation would declare a gate the arm did not choose.
func withoutGentleSession(base []string) []string {
	if base == nil {
		return nil
	}
	out := make([]string, 0, len(base))
	for _, e := range base {
		switch {
		case strings.HasPrefix(e, GentleChildEnv+"="),
			strings.HasPrefix(e, mode.GentleObservationEnv+"="),
			strings.HasPrefix(e, LegacyGentleObservationEnv+"="):
			continue
		}
		out = append(out, e)
	}
	return out
}

// tspStateEnvNames are the variables internal/state/state.go Root reads, in its own order: the first one set wins,
// so the isolated root is written last and every inherited one is dropped.
var tspStateEnvNames = []string{"TSP_HOME", "TPP_HOME", "RDD_PLUS_HOME"}

// EnableProductLoop turns the opt-in headless loop on in the state root a product run owns: the same
// <agent dir>/home/.config/tsp piProductEnv pins as TSP_HOME, which is the file internal/state reads. The product arm
// exists to measure what the extension does after a run, and the loop is off by default, so the arm has to switch it
// on itself — in its own throwaway root, never the operator's, and without touching the toggles already there.
func EnableProductLoop(agentDir string) error {
	path := filepath.Join(agentDir, IsolatedHomeDir, ".config", "tsp", "state.json")
	current := &state.State{SchemaVersion: 1}
	if b, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(b, current); err != nil {
			return fmt.Errorf("read the product arm's state %s: %w", path, err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read the product arm's state %s: %w", path, err)
	}
	if current.SchemaVersion != 1 {
		return fmt.Errorf("the product arm's state %s has schema version %d", path, current.SchemaVersion)
	}
	if current.Features == nil {
		current.Features = make(map[string]state.FeatureState)
	}
	current.Features[feature.HeadlessLoopID] = state.FeatureState{Enabled: true, UpdatedAt: time.Now().UTC().Format(time.RFC3339)}
	b, err := json.MarshalIndent(current, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return state.WriteAtomic(path, append(b, '\n'))
}

// piProductEnv is piEnv plus the observation the tsp extension's own protocol reads. A print-mode session has no
// UI, so nobody can answer the extension's offer; an accepting user is answered deterministically by declaring the
// gate the extension's non-interactive path acts on, and the run is then held to the discipline it was asked for.
func piProductEnv(base []string, cfgDir, binDir string) []string {
	env := piEnv(base, cfgDir, binDir)
	if env == nil {
		// No config dir and no build under test: keep what the process inherited, minus the parent session.
		env = withoutGentleSession(base)
	}
	// The product arm runs the extension, whose own `tsp` children resolve their state root from these: inherited,
	// a run would read and write the operator's findings registry instead of its own (#471). The root rides the
	// throwaway config's home, the same isolated HOME pi already gets.
	if cfgDir != "" {
		env = withoutTspState(env, filepath.Join(cfgDir, IsolatedHomeDir, ".config", "tsp"))
	}
	return append(env, mode.GentleObservationEnv+"="+mode.GentleObservationValue)
}

// withTmpDir points the agent's temporary tree at dir, replacing whatever the shell exported. A run's temporary
// tree is its own: the shared temp root holds other runs' workspaces and configs, so a path under it is not the run
// reading itself.
func withTmpDir(base []string, dir string) []string {
	if dir == "" {
		return base
	}
	out := make([]string, 0, len(base)+1)
	for _, e := range base {
		if strings.HasPrefix(e, "TMPDIR=") {
			continue
		}
		out = append(out, e)
	}
	return append(out, "TMPDIR="+dir)
}

// withoutTspState drops every inherited tsp state root and pins the one this run owns.
func withoutTspState(env []string, root string) []string {
	out := make([]string, 0, len(env)+1)
	for _, e := range env {
		inherited := false
		for _, name := range tspStateEnvNames {
			if strings.HasPrefix(e, name+"=") {
				inherited = true
				break
			}
		}
		if !inherited {
			out = append(out, e)
		}
	}
	return append(out, tspStateEnvNames[0]+"="+root)
}

// codexEnv is the same contract for Codex: CODEX_HOME is where it reads its login, config, AGENTS.md
// and skills, so a throwaway CODEX_HOME holding only the login is what makes a codex run bare.
func codexEnv(base []string, cfgDir, binDir string) []string {
	return isolateHome(agentEnvWith(base, CodexConfigEnv, cfgDir, binDir), cfgDir)
}

// isolateHome points HOME at cfgDir's own home when the config carries one, so nothing the operator keeps
// under HOME (~/.agents/skills, ~/.codex, ~/.claude, AGENTS.md) reaches the agent. The Go build cache stays
// the operator's: it holds compiled packages, never instructions.
func isolateHome(env []string, cfgDir string) []string {
	if env == nil || cfgDir == "" {
		return env
	}
	home := filepath.Join(cfgDir, IsolatedHomeDir)
	if st, err := os.Stat(home); err != nil || !st.IsDir() {
		return env
	}
	out := make([]string, 0, len(env)+2)
	operatorHome, goCache := "", false
	for _, e := range env {
		switch {
		case strings.HasPrefix(e, "HOME="):
			operatorHome = strings.TrimPrefix(e, "HOME=")
			continue
		// XDG's home-scoped directories are operator configuration too: left alone they point at the
		// operator's own config, data, state, and cache whatever HOME says.
		case strings.HasPrefix(e, "XDG_CONFIG_HOME="), strings.HasPrefix(e, "XDG_DATA_HOME="),
			strings.HasPrefix(e, "XDG_STATE_HOME="), strings.HasPrefix(e, "XDG_CACHE_HOME="):
			continue
		case strings.HasPrefix(e, "GOCACHE="):
			goCache = true
		}
		out = append(out, e)
	}
	out = append(out, "HOME="+home)
	if operatorHome != "" && !goCache {
		out = append(out, "GOCACHE="+filepath.Join(operatorHome, ".cache", "go-build"))
	}
	return out
}

func agentEnvWith(base []string, configKey, cfgDir, binDir string) []string {
	if cfgDir == "" && binDir == "" {
		return nil
	}
	out := make([]string, 0, len(base)+1)
	prefix := configKey + "="
	for _, e := range base {
		switch {
		case configKey != "" && strings.HasPrefix(e, prefix):
			continue
		case binDir != "" && strings.HasPrefix(e, "PATH="):
			out = append(out, "PATH="+binDir+string(os.PathListSeparator)+strings.TrimPrefix(e, "PATH="))
		default:
			out = append(out, e)
		}
	}
	if configKey != "" && cfgDir != "" {
		out = append(out, prefix+cfgDir)
	}
	return out
}

// AgyAuthFile is the sole login file copied into an isolated Antigravity home.
const AgyAuthFile = "antigravity-oauth-token"

// DefaultAgyConfigDir is where Antigravity keeps its login.
func DefaultAgyConfigDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".gemini", "antigravity-cli")
}

// AgySkillFile names the skill loaded from the isolated HOME.
func AgySkillFile(cfgDir string) string {
	return filepath.Join(cfgDir, IsolatedHomeDir, ".gemini", "config", "skills", BenchSkill, "SKILL.md")
}

// WriteBenchAgyConfig builds an isolated home with only the login and skill under test.
func WriteBenchAgyConfig(dir, from string) error { return writeAgyConfig(dir, from, true) }

func writeAgyConfig(dir, from string, skill bool) error {
	if err := writeIsolatedHome(dir); err != nil {
		return err
	}
	gemini := filepath.Join(dir, IsolatedHomeDir, ".gemini")
	login := filepath.Join(gemini, "antigravity-cli")
	if err := os.MkdirAll(login, 0o700); err != nil {
		return err
	}
	// Never link the operator's working token: refresh failures must stay in this copy (F25).
	if err := copyFile(filepath.Join(from, AgyAuthFile), filepath.Join(login, AgyAuthFile)); err != nil {
		return err
	}
	if !skill {
		return nil
	}
	config := filepath.Join(gemini, "config")
	if err := writeSkillTree(config, BenchSkill); err != nil {
		return err
	}
	return verifySkillTree(config, BenchSkill)
}

func agyEnv(base []string, cfgDir, binDir string) []string {
	env := isolateHome(agentEnvWith(withoutGentleSession(base), "", cfgDir, binDir), cfgDir)
	if cfgDir != "" {
		env = withoutTspState(env, filepath.Join(cfgDir, IsolatedHomeDir, ".config", "tsp"))
	}
	return env
}

// DefaultCodexConfigDir is where Codex keeps its login when CODEX_HOME is unset.
func DefaultCodexConfigDir() string {
	if dir := os.Getenv(CodexConfigEnv); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".codex")
}

// DefaultPiConfigDir is where Pi keeps its agent directory when PI_CODING_AGENT_DIR is unset; the
// benchmark reads the operator's credentials from there to copy them into a throwaway config.
func DefaultPiConfigDir() string {
	if dir := os.Getenv(PiConfigEnv); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".pi", "agent")
}
