package sync

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/alesierraalta/tsp/internal/manifest"
)

// Host is an installed agent host and the directory from which it loads skills. For hosts
// whose payload is not a skill tree (Pi), SkillsDir is the host's managed root instead and
// the manifest places components under the host's own convention.
type Host struct {
	Name      string
	ConfigDir string
	SkillsDir string
	// SkillRoot is where skill components land when the host loads skills from another
	// directory than SkillsDir (Pi); empty means SkillsDir.
	SkillRoot string
}

// componentDir is the directory a component of this kind lands under on the host.
func (h Host) componentDir(kind manifest.Kind) string {
	if kind == manifest.KindSkill && h.SkillRoot != "" {
		return h.SkillRoot
	}
	return h.SkillsDir
}

// managedRoots lists every directory the host's components land under.
func (h Host) managedRoots() []string {
	if h.SkillRoot == "" || h.SkillRoot == h.SkillsDir {
		return []string{h.SkillsDir}
	}
	return []string{h.SkillsDir, h.SkillRoot}
}

// PiHost is the opt-in Pi host: SkillsDir is Pi's extension directory, so the shared claim
// layout lands the extension at <SkillsDir>/<component>/index.ts, which is the path Pi loads.
// Skills land in SkillRoot, Pi's own skill root, which it discovers on a normal request and
// prefers over a same-named skill in ~/.agents/skills. Discovery never offers Pi; a caller that
// wants it passes this host directly — `sync --hosts pi` is the CLI spelling of that opt-in.
func PiHost(home string) Host {
	return hostForConfig("pi", filepath.Join(home, ".pi"))
}

// hostForConfig rebuilds a host from its name and recorded config directory, deriving the
// managed roots that host actually loads content from: the skill hosts read <config>/skills,
// while Pi loads extensions from agent/extensions and skills from agent/skills. Uninstall
// reconstructs hosts from state records with it, so a Pi file recorded under either root is
// classified against its real claims instead of being mistaken for an orphan.
func hostForConfig(name, configDir string) Host {
	if name == "pi" {
		return Host{Name: name, ConfigDir: configDir,
			SkillsDir: filepath.Join(configDir, "agent", "extensions"),
			SkillRoot: filepath.Join(configDir, "agent", "skills")}
	}
	return Host{Name: name, ConfigDir: configDir, SkillsDir: filepath.Join(configDir, "skills")}
}

// Discovery is the non-fatal result of looking for host configuration directories.
type Discovery struct {
	Hosts           []Host
	LookedFor       []string
	Problems        []string
	ClaudeConfigDir string
}

var knownHosts = []string{"claude", "opencode", "gemini", "antigravity", "codex"}

// KnownHosts returns the host names accepted by --hosts, in report order.
func KnownHosts() []string {
	return append([]string(nil), knownHosts...)
}

// geminiCLIEvidence tells the Gemini CLI apart from Anti-Gravity, which keeps its own tree under the
// same parent directory. The CLI installs settings.json the first time it runs; a directory holding
// Anti-Gravity's tree and no settings file is agy, not a CLI with no configuration.
func geminiCLIEvidence(configDir string) bool {
	if info, err := os.Stat(filepath.Join(configDir, "settings.json")); err == nil && !info.IsDir() {
		return true
	}
	_, err := os.Stat(filepath.Join(configDir, "antigravity"))
	return errors.Is(err, os.ErrNotExist)
}

// DiscoverHosts finds installed hosts under home. The optional Claude directory is the
// --config-dir override; when omitted, Claude is looked for at home/.claude.
func DiscoverHosts(home string, claudeConfigDir ...string) Discovery {
	claudeDir := filepath.Join(home, ".claude")
	claudeOverride := len(claudeConfigDir) > 0 && claudeConfigDir[0] != ""
	if claudeOverride {
		claudeDir = claudeConfigDir[0]
	}
	result := Discovery{ClaudeConfigDir: claudeDir}
	candidates := []Host{
		{Name: "claude", ConfigDir: claudeDir, SkillsDir: filepath.Join(claudeDir, "skills")},
		{Name: "opencode", ConfigDir: filepath.Join(home, ".config", "opencode"), SkillsDir: filepath.Join(home, ".config", "opencode", "skills")},
		{Name: "gemini", ConfigDir: filepath.Join(home, ".gemini"), SkillsDir: filepath.Join(home, ".gemini", "skills")},
		// Anti-Gravity keeps its own tree under the Gemini config directory and reads skills from
		// there, not from ~/.gemini/skills: two hosts, two directories, both discovered.
		{Name: "antigravity", ConfigDir: filepath.Join(home, ".gemini", "antigravity"), SkillsDir: filepath.Join(home, ".gemini", "antigravity", "skills")},
		{Name: "codex", ConfigDir: filepath.Join(home, ".codex"), SkillsDir: filepath.Join(home, ".codex", "skills")},
	}
	for _, candidate := range candidates {
		result.LookedFor = append(result.LookedFor, candidate.ConfigDir)
	}

	homeAvailable := true
	if strings.TrimSpace(home) == "" {
		homeAvailable = false
		result.Problems = append(result.Problems, "home directory is missing")
	} else if info, err := os.Stat(home); err != nil {
		homeAvailable = false
		if errors.Is(err, os.ErrNotExist) {
			result.Problems = append(result.Problems, fmt.Sprintf("home directory does not exist: %s", home))
		} else {
			result.Problems = append(result.Problems, fmt.Sprintf("cannot probe home directory %s: %v", home, err))
		}
	} else if !info.IsDir() {
		homeAvailable = false
		result.Problems = append(result.Problems, fmt.Sprintf("home path is not a directory: %s", home))
	}

	for _, candidate := range candidates {
		if !homeAvailable && !(claudeOverride && candidate.Name == "claude") {
			continue
		}
		info, err := os.Stat(candidate.ConfigDir)
		switch {
		case errors.Is(err, os.ErrNotExist) && claudeOverride && candidate.Name == "claude":
			result.Hosts = append(result.Hosts, candidate)
		case errors.Is(err, os.ErrNotExist):
			continue
		case err != nil:
			result.Problems = append(result.Problems, fmt.Sprintf("cannot probe %s config dir %s: %v", candidate.Name, candidate.ConfigDir, err))
		case !info.IsDir():
			result.Problems = append(result.Problems, fmt.Sprintf("%s config path is not a directory: %s", candidate.Name, candidate.ConfigDir))
		default:
			if candidate.Name == "gemini" && !geminiCLIEvidence(candidate.ConfigDir) {
				continue
			}
			result.Hosts = append(result.Hosts, candidate)
		}
	}
	if len(result.Hosts) == 0 {
		result.Problems = append(result.Problems, fmt.Sprintf("no installed hosts found; looked for: %s", strings.Join(result.LookedFor, ", ")))
	}
	return result
}
