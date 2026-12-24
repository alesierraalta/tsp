package bench

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/assets"
	"github.com/alesierraalta/tsp/internal/feature"
)

// A benchmark case must measure the testing skills, not whatever else the machine's global
// configuration makes a session do. The agent runs against a config directory the run owns.
func TestMinimalConfigHoldsTheSkillsAndNothingElse(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(real, CredentialsFile), []byte(`{"token":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "cfg")
	if err := WriteBenchConfig(cfg, real); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cfg, "skills", "test-strategy", "SKILL.md")); err != nil {
		t.Fatalf("the skills under test must be installed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cfg, "CLAUDE.md")); !os.IsNotExist(err) {
		t.Fatal("a global CLAUDE.md would add instructions the benchmark is not measuring")
	}
	data, err := os.ReadFile(filepath.Join(cfg, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, unwanted := range []string{"hooks", "mcpServers", "enabledPlugins"} {
		if strings.Contains(string(data), unwanted) {
			t.Fatalf("settings must carry no %s: %s", unwanted, data)
		}
	}
	// Without the operator's credentials the agent cannot log in and every case fails at once.
	// F25: a copy, never a link — a refresh that fails may damage only this throwaway directory.
	cred := filepath.Join(cfg, CredentialsFile)
	st, err := os.Lstat(cred)
	if err != nil {
		t.Fatalf("credentials must be copied into the throwaway config: %v", err)
	}
	if st.Mode()&os.ModeSymlink != 0 {
		t.Fatal("credentials must be a copy, not a link: a write through the link empties the operator's login")
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("credentials mode = %v, want 0600", st.Mode().Perm())
	}
	if src, err := os.Stat(filepath.Join(real, CredentialsFile)); err == nil && os.SameFile(src, st) {
		t.Fatal("the copy must not be the operator's own file")
	}
	got, err := os.ReadFile(cred)
	if err != nil || string(got) != `{"token":"x"}` {
		t.Fatalf("credentials unreadable in the copy: %v %s", err, got)
	}
}

// A config directory built with no credentials to copy is still usable; it simply cannot log in,
// which the run reports as a failed case rather than a recall of zero.
func TestBenchConfigWithoutCredentials(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "cfg")
	if err := WriteBenchConfig(cfg, filepath.Join(t.TempDir(), "absent")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(cfg, CredentialsFile)); !os.IsNotExist(err) {
		t.Fatal("nothing to link, so nothing must be created")
	}
}

// The skill now tells the flow to run `tpp plan init`, so the agent has to be able to find
// the binary that is under test, not whichever one happens to be installed.
func TestAgentEnvPutsTheRunningBinaryFirstOnPath(t *testing.T) {
	env := agentEnv([]string{"PATH=/bin:/usr/bin"}, "/cfg", "/repo/bin")
	for _, e := range env {
		if strings.HasPrefix(e, "PATH=") {
			if e != "PATH=/repo/bin:/bin:/usr/bin" {
				t.Fatalf("path = %q", e)
			}
			return
		}
	}
	t.Fatal("no PATH in the agent environment")
}

func TestAgentEnvPointsAtTheGivenConfig(t *testing.T) {
	env := agentEnv([]string{"PATH=/bin", "CLAUDE_CONFIG_DIR=/old", "HOME=/h"}, "/new", "")
	var got []string
	for _, e := range env {
		if strings.HasPrefix(e, "CLAUDE_CONFIG_DIR=") {
			got = append(got, e)
		}
	}
	if len(got) != 1 || got[0] != "CLAUDE_CONFIG_DIR=/new" {
		t.Fatalf("config dir env = %v", got)
	}
	if agentEnv([]string{"PATH=/bin"}, "", "") != nil {
		t.Fatal("without a config dir the agent must inherit the environment unchanged")
	}
}

// writePiSource builds a stand-in operator agent directory holding the two files a Pi run needs.
func writePiSource(t *testing.T) string {
	t.Helper()
	src := filepath.Join(t.TempDir(), "operator")
	if err := os.MkdirAll(src, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		PiAuthFile:        `{"opencode":{"type":"api_key","key":"operator-token"}}`,
		PiModelsStoreFile: `{"models":[]}`,
	} {
		if err := os.WriteFile(filepath.Join(src, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return src
}

// F25: the throwaway Claude config linked the operator's credentials and a failed refresh wrote an
// empty token through the link, logging the operator out everywhere. Pi must be safe by
// construction, so its credentials are copies: a refresh can only damage the copy the run discards.
func TestPiBenchConfigCopiesCredentialsInsteadOfLinkingThem(t *testing.T) {
	src := writePiSource(t)
	cfg := filepath.Join(t.TempDir(), "cfg")
	if err := WriteBenchPiConfig(cfg, src); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{PiAuthFile, PiModelsStoreFile} {
		st, err := os.Lstat(filepath.Join(cfg, name))
		if err != nil {
			t.Fatalf("%s must be copied into the throwaway config: %v", name, err)
		}
		if !st.Mode().IsRegular() {
			t.Fatalf("%s must be a regular file, not a link: mode %v", name, st.Mode())
		}
	}
	copy, err := os.ReadFile(filepath.Join(cfg, PiAuthFile))
	if err != nil || !strings.Contains(string(copy), "operator-token") {
		t.Fatalf("the copy must carry the operator's token: %v %s", err, copy)
	}
	// The point of the copy: whatever a run does to its own file, the source keeps its token.
	source, err := os.ReadFile(filepath.Join(src, PiAuthFile))
	if err != nil || !strings.Contains(string(source), "operator-token") {
		t.Fatalf("the source must still hold its token after the writer ran: %v %s", err, source)
	}
}

// A benchmark case must measure the testing skills and nothing else: the Pi config carries the
// same skill files the Claude one does, points Pi at them, and loads no packages at all.
func TestPiBenchConfigHoldsTheSkillsAndNothingElse(t *testing.T) {
	src := writePiSource(t)
	dir := t.TempDir()
	cfg, claude := filepath.Join(dir, "pi"), filepath.Join(dir, "claude")
	if err := WriteBenchPiConfig(cfg, src); err != nil {
		t.Fatal(err)
	}
	if err := WriteBenchConfig(claude, src); err != nil {
		t.Fatal(err)
	}
	// Both runners must measure the same skill content, byte for byte.
	want, err := os.ReadFile(filepath.Join(claude, "skills", "test-strategy", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(cfg, "skills", "test-strategy", "SKILL.md"))
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("the Pi config must hold the same skills: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(cfg, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var settings map[string]any
	if err := json.Unmarshal(data, &settings); err != nil {
		t.Fatal(err)
	}
	abs, err := filepath.Abs(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if skills, ok := settings["skills"].([]any); !ok || len(skills) != 1 || skills[0] != filepath.Join(abs, "skills") {
		t.Fatalf("skills must point at this directory's skills: %v", settings["skills"])
	}
	if packages, ok := settings["packages"].([]any); !ok || len(packages) != 0 {
		t.Fatalf("packages must be empty so the operator's extensions and MCP servers do not load: %v", settings["packages"])
	}
	if trust, _ := settings["defaultProjectTrust"].(string); trust != "never" {
		t.Fatalf("a non-interactive run must ignore project-local resources: %v", settings["defaultProjectTrust"])
	}
	for _, unwanted := range []string{"extensions", "prompts", "themes", "mcpServers"} {
		if _, ok := settings[unwanted]; ok {
			t.Fatalf("settings must carry no %s: %s", unwanted, data)
		}
	}
	// Nothing else lands in the directory: an agent dir is a whole configuration, not just settings.
	entries, err := os.ReadDir(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	wantNames := PiAuthFile + ", " + IsolatedHomeDir + ", " + PiModelsStoreFile + ", settings.json, skills"
	if got := strings.Join(names, ", "); got != wantNames {
		t.Fatalf("throwaway config holds %q, want %q", got, wantNames)
	}
}

// Without the operator's credentials the writer must still build a config: the run then reports the
// CLI's own authentication error, which is a failed case, instead of failing to start at all.
func TestPiBenchConfigWithoutCredentials(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "cfg")
	if err := WriteBenchPiConfig(cfg, filepath.Join(t.TempDir(), "absent")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{PiAuthFile, PiModelsStoreFile} {
		if _, err := os.Lstat(filepath.Join(cfg, name)); !os.IsNotExist(err) {
			t.Fatalf("nothing to copy, so %s must not be created", name)
		}
	}
	if _, err := os.Stat(filepath.Join(cfg, "settings.json")); err != nil {
		t.Fatalf("the config must still be usable: %v", err)
	}
}

// PI_CODING_AGENT_DIR is what points Pi at the throwaway config, and PATH is what makes the agent
// run the build under test rather than the installed one.
func TestPiEnvPointsAtTheThrowawayConfigAndTheBinaryUnderTest(t *testing.T) {
	env := piEnv([]string{"PATH=/bin:/usr/bin", "PI_CODING_AGENT_DIR=/old", "HOME=/h"}, "/cfg", "/repo/bin")
	var path, config []string
	for _, e := range env {
		switch {
		case strings.HasPrefix(e, "PATH="):
			path = append(path, e)
		case strings.HasPrefix(e, "PI_CODING_AGENT_DIR="):
			config = append(config, e)
		}
	}
	if len(path) != 1 || path[0] != "PATH=/repo/bin:/bin:/usr/bin" {
		t.Fatalf("path = %v", path)
	}
	if len(config) != 1 || config[0] != "PI_CODING_AGENT_DIR=/cfg" {
		t.Fatalf("agent dir = %v", config)
	}
	if piEnv([]string{"PATH=/bin"}, "", "") != nil {
		t.Fatal("without an agent dir the agent must inherit the environment unchanged")
	}
}

// A bench-all config carries every embedded skill, byte for byte, so a skill that routes to a sibling can load
// it; it is isolated exactly like the bench config. The single-skill check refuses it, so the two modes cannot
// be mistaken for each other.
func TestPiBenchAllConfigHoldsEveryEmbeddedSkill(t *testing.T) {
	src := writePiSource(t)
	cfg := filepath.Join(t.TempDir(), "pi")
	if err := WriteBenchAllPiConfig(cfg, src); err != nil {
		t.Fatal(err)
	}
	for _, name := range assets.SkillNames() {
		want, err := fs.ReadFile(assets.Skills(), name+"/SKILL.md")
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(cfg, "skills", name, "SKILL.md"))
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("%s: the bench-all config must hold the embedded skill: %v", name, err)
		}
	}
	data, err := os.ReadFile(filepath.Join(cfg, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var settings map[string]any
	if err := json.Unmarshal(data, &settings); err != nil {
		t.Fatal(err)
	}
	if packages, ok := settings["packages"].([]any); !ok || len(packages) != 0 {
		t.Fatalf("packages must be empty: %v", settings["packages"])
	}
	if err := VerifyBenchAllSkills(cfg); err != nil {
		t.Fatalf("VerifyBenchAllSkills on a fresh bench-all config: %v", err)
	}
	if err := VerifyBenchSkills(cfg); err == nil {
		t.Fatal("the single-skill check must refuse a config that carries every skill")
	}
	if err := os.WriteFile(filepath.Join(cfg, "skills", "rag-audit-evaluator", "SKILL.md"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := VerifyBenchAllSkills(cfg); err == nil {
		t.Fatal("VerifyBenchAllSkills must refuse a changed sibling")
	}
}

// The product arm runs Pi the way a user runs it with `tsp sync --hosts pi` installed: the same skill the bench
// config carries, plus the tsp extension at the path the synchronizer writes it to (<agent dir>/extensions/tpp/
// index.ts, byte for byte), and nothing else of the operator's. The extension is what enforces the skill's late
// steps, so the arm measures the product and not a half of it.
func TestPiProductConfigHoldsTheSkillAndTheExtension(t *testing.T) {
	src := writePiSource(t)
	cfg := filepath.Join(t.TempDir(), "pi")
	// A directory an earlier build left behind: the product config removes it, so no other extension lingers.
	stale := filepath.Join(cfg, "extensions", "operator", "index.ts")
	if err := os.MkdirAll(filepath.Dir(stale), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stale, []byte("operator extension"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteBenchProductPiConfig(cfg, src); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cfg, "extensions", "operator")); !os.IsNotExist(err) {
		t.Fatal("a stale extension from an earlier build must not survive the writer")
	}
	// The skill under test is the same one the bench config carries, byte for byte.
	claude := filepath.Join(t.TempDir(), "claude")
	if err := WriteBenchConfig(claude, src); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join(claude, "skills", BenchSkill, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(cfg, "skills", BenchSkill, "SKILL.md"))
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("the product config must hold the same skill: %v", err)
	}
	// The extension lands exactly where `tsp sync --hosts pi` puts it, with the embedded bytes.
	source, rel, err := assets.Tree("hosts/pi/tsp.ts")
	if err != nil {
		t.Fatal(err)
	}
	embedded, err := fs.ReadFile(source, rel)
	if err != nil {
		t.Fatal(err)
	}
	installed, err := os.ReadFile(PiExtensionFile(cfg))
	if err != nil || !bytes.Equal(installed, embedded) {
		t.Fatalf("the product config must carry the tsp extension at %s: %v", PiExtensionFile(cfg), err)
	}
	moduleSource, moduleRel, err := assets.Tree("hosts/pi/tsp/memory.ts")
	if err != nil {
		t.Fatal(err)
	}
	embeddedModule, err := fs.ReadFile(moduleSource, moduleRel)
	if err != nil {
		t.Fatal(err)
	}
	modulePath := filepath.Join(filepath.Dir(PiExtensionFile(cfg)), "tsp", "memory.ts")
	installedModule, err := os.ReadFile(modulePath)
	if err != nil || !bytes.Equal(installedModule, embeddedModule) {
		t.Fatalf("the product config must carry the tsp extension module at %s: %v", modulePath, err)
	}
	// No other skill rides along, and no package, extension, prompt or MCP server of the operator's.
	if _, err := os.Stat(filepath.Join(cfg, "skills", "rag-audit-evaluator")); !os.IsNotExist(err) {
		t.Fatal("the product config carries only the skill under test, like the bench config")
	}
	data, err := os.ReadFile(filepath.Join(cfg, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var settings map[string]any
	if err := json.Unmarshal(data, &settings); err != nil {
		t.Fatal(err)
	}
	if packages, ok := settings["packages"].([]any); !ok || len(packages) != 0 {
		t.Fatalf("packages must be empty so no operator extension loads: %v", settings["packages"])
	}
	if _, ok := settings["extensions"]; ok {
		t.Fatalf("the extension is loaded by the run, not discovered from settings: %s", data)
	}
	// Nothing else lands in the directory: an agent dir is a whole configuration.
	entries, err := os.ReadDir(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	wantNames := PiAuthFile + ", extensions, " + IsolatedHomeDir + ", " + PiModelsStoreFile + ", settings.json, skills"
	if got := strings.Join(names, ", "); got != wantNames {
		t.Fatalf("product config holds %q, want %q", got, wantNames)
	}
	if err := VerifyBenchSkills(cfg); err != nil {
		t.Fatalf("a product config carries exactly the skill under test: %v", err)
	}
	if err := VerifyBenchAllSkills(cfg); err == nil {
		t.Fatal("the product config must not be mistaken for one that carries every skill")
	}
	// The extension is verified against the embedded bytes, so a truncated install is refused, not measured.
	if err := os.WriteFile(PiExtensionFile(cfg), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := VerifyProductExtension(cfg); err == nil {
		t.Fatal("VerifyProductExtension must refuse an extension that differs from the embedded bytes")
	}
}

// Verification covers every extension file, not just the entry: a missing or changed module is refused.
func TestVerifyProductExtensionChecksEveryModule(t *testing.T) {
	src := writePiSource(t)
	for _, tc := range []struct {
		name   string
		mutate func(t *testing.T, module string)
	}{
		{name: "missing", mutate: func(t *testing.T, module string) {
			if err := os.Remove(module); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "modified", mutate: func(t *testing.T, module string) {
			if err := os.WriteFile(module, []byte("// changed\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := filepath.Join(t.TempDir(), "pi")
			if err := WriteBenchProductPiConfig(cfg, src); err != nil {
				t.Fatal(err)
			}
			module := filepath.Join(filepath.Dir(PiExtensionFile(cfg)), "tsp", "memory.ts")
			tc.mutate(t, module)
			if err := VerifyProductExtension(cfg); err == nil {
				t.Fatalf("VerifyProductExtension accepted a %s module at %s", tc.name, module)
			}
		})
	}
}

// Claude Code reads skills and instructions from HOME (~/.claude/skills, ~/.claude/CLAUDE.md) whatever
// CLAUDE_CONFIG_DIR says. In the RDD vs TSP study (#372, #390) 11 of 66 TSP runs loaded the operator's own
// branch-isolation skill that way, wrote their tests in a worktree the bench never reads, and scored 4/11. A run
// with the bench config gets a HOME of its own, so only the skill under test reaches it.
func TestClaudeBenchRunsGetAHomeOfTheirOwn(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(real, CredentialsFile), []byte(`{"token":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "cfg")
	if err := WriteBenchConfig(cfg, real); err != nil {
		t.Fatal(err)
	}
	operator := filepath.Join(dir, "operator")
	env := agentEnv([]string{"HOME=" + operator, "XDG_CONFIG_HOME=" + operator + "/.config", "PATH=/usr/bin"}, cfg, "")
	if got := envValues(env, "HOME"); !reflect.DeepEqual(got, []string{filepath.Join(cfg, IsolatedHomeDir)}) {
		t.Fatalf("HOME = %v, want only the config's own home", got)
	}
	if got := envValues(env, "XDG_CONFIG_HOME"); len(got) != 0 {
		t.Fatalf("XDG_CONFIG_HOME = %v, want the operator's dropped", got)
	}
	if got := envValues(env, ClaudeConfigEnv); !reflect.DeepEqual(got, []string{cfg}) {
		t.Fatalf("%s = %v, want the bench config", ClaudeConfigEnv, got)
	}
	if entries, err := os.ReadDir(filepath.Join(cfg, IsolatedHomeDir)); err != nil || len(entries) != 0 {
		t.Fatalf("the isolated home must exist and be empty: %v %v", entries, err)
	}
}

// A run that inherits the operator's configuration keeps the operator's HOME: isolating it is what the bench
// config is for, not what an inherited run asked for.
func TestClaudeInheritedRunsKeepTheOperatorsHome(t *testing.T) {
	if env := agentEnv([]string{"HOME=/home/op"}, "", ""); env != nil {
		t.Fatalf("inherited env = %v, want the process environment untouched (nil)", env)
	}
}

// Claude Code loads every ancestor's CLAUDE.md, so a workspace under the operator's home receives the operator's
// ~/.claude/CLAUDE.md whatever HOME says (#392). A run with its own config reads settings and memory from that
// config alone; a run that inherits the operator's configuration keeps every source.
func TestClaudeArgsKeepAnIsolatedRunToItsOwnConfig(t *testing.T) {
	isolated := strings.Join(claudeArgs("prompt", Options{ConfigDir: "/cfg", MaxTurns: 5, Model: "haiku"}), " ")
	if !strings.Contains(isolated, "--setting-sources user") {
		t.Fatalf("isolated args = %q, want --setting-sources user", isolated)
	}
	inherited := strings.Join(claudeArgs("prompt", Options{MaxTurns: 5}), " ")
	if strings.Contains(inherited, "--setting-sources") {
		t.Fatalf("inherited args = %q, want no setting-sources restriction", inherited)
	}
	for _, want := range []string{"-p prompt", "--output-format stream-json", "--max-turns 5", "--permission-mode bypassPermissions"} {
		if !strings.Contains(inherited, want) {
			t.Fatalf("args = %q, want %q", inherited, want)
		}
	}
}

// The product arm measures the product as configured, and the headless loop is opt-in, so the arm has to turn it on
// in the throwaway state root it owns — the same <agent config>/home/.config/tsp piProductEnv pins as TSP_HOME, which
// internal/state reads. Nothing of the operator's is touched, and the rest of the state file survives.
func TestTheProductArmEnablesTheHeadlessLoopInItsOwnStateRoot(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "pi")
	root := filepath.Join(cfg, IsolatedHomeDir, ".config", "tsp")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	// A state entry an earlier configuration carried: the loop toggle is added, nothing else is lost.
	existing := `{"schemaVersion":1,"features":{"feedback":{"enabled":true}}}`
	if err := os.WriteFile(filepath.Join(root, "state.json"), []byte(existing), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := EnableProductLoop(cfg); err != nil {
		t.Fatalf("EnableProductLoop: %v", err)
	}
	// The root it wrote is the one the product env pins for the extension's own children.
	env := piProductEnv([]string{"PATH=/bin"}, cfg, "")
	if got := envValues(env, "TSP_HOME"); !reflect.DeepEqual(got, []string{root}) {
		t.Fatalf("TSP_HOME = %v, want %s", got, root)
	}
	t.Setenv("TSP_HOME", root)
	if enabled, err := feature.Enabled(feature.HeadlessLoopID); err != nil || !enabled {
		t.Fatalf("headless-loop = %v, %v; the product arm must turn it on", enabled, err)
	}
	if enabled, err := feature.Enabled("feedback"); err != nil || !enabled {
		t.Fatalf("feedback = %v, %v; an existing toggle must survive", enabled, err)
	}
}

// A loop reading and one that never drove the loop are different instruments: the product arm records that it turned
// the feature on, so compare refuses the pair instead of reading the loop's turns as noise.
func TestAProductReadingRecordsTheHeadlessLoop(t *testing.T) {
	if p := provenanceForRun(Options{ConfigMode: ConfigProduct}, "sha256:corpus", 1); !p.HeadlessLoop {
		t.Fatal("a product reading must record that it enabled the headless loop")
	}
	for _, mode := range []string{ConfigBench, ConfigBenchAll, ConfigNone} {
		if p := provenanceForRun(Options{ConfigMode: mode}, "sha256:corpus", 1); p.HeadlessLoop {
			t.Fatalf("%s: a reading without the extension must not claim the headless loop", mode)
		}
	}
}

// The per-run copy carries the operator's copied login, so every directory under it stays owner-only: a 0755
// directory inside the agent config tree lets another local user read the credential path even when the file
// itself is 0600.
func TestCloneAgentConfigKeepsTheTokenTreePrivate(t *testing.T) {
	from := t.TempDir()
	login := filepath.Join(from, IsolatedHomeDir, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(login, 0o700); err != nil {
		t.Fatal(err)
	}
	token := filepath.Join(login, AgyAuthFile)
	if err := os.WriteFile(token, []byte("synthetic-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	to := filepath.Join(t.TempDir(), "agent-config")
	if err := cloneAgentConfig(from, to, ConfigBench); err != nil {
		t.Fatalf("cloneAgentConfig: %v", err)
	}

	if err := filepath.WalkDir(to, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() && info.Mode().Perm() != 0o700 {
			t.Errorf("directory %s = %04o, want 0700: it holds the copied login", path, info.Mode().Perm())
		}
		if d.Name() == AgyAuthFile && info.Mode().Perm() != 0o600 {
			t.Errorf("%s = %04o, want 0600", path, info.Mode().Perm())
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
