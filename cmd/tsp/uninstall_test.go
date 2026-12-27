package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The command must be discoverable from the usage text alone.
func TestCLIUninstallIsListedInTheUsage(t *testing.T) {
	bin := buildCLI(t)
	out, code := runCLI(t, bin)
	if code != 2 {
		t.Fatalf("no command = %d, want 2\n%s", code, out)
	}
	if !strings.Contains(out, "uninstall") {
		t.Fatalf("usage does not list uninstall:\n%s", out)
	}
}

// The lifecycle contract against a seeded install: --dry-run exits 0 and mutates nothing, and the
// real run takes the skills and the gate off the machine while the foreign file stays.
func TestCLIUninstallDryRunExitsZeroThenARealRunRemoves(t *testing.T) {
	bin := buildCLI(t)
	home := t.TempDir()
	cfg := t.TempDir()
	if out, code := runCLIEnv(t, bin, []string{"TPP_HOME=" + home}, "sync", "--config-dir", cfg); code != 0 {
		t.Fatalf("sync = %d\n%s", code, out)
	}
	foreign := filepath.Join(cfg, "skills", "unrelated", "README.md")
	if err := os.MkdirAll(filepath.Dir(foreign), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(foreign, []byte("keep me\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(home, "state.json")
	settingsPath := filepath.Join(cfg, "settings.json")
	stateBefore, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	settingsBefore, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	skills, err := os.ReadDir(filepath.Join(cfg, "skills"))
	if err != nil {
		t.Fatal(err)
	}

	out, code := runCLIEnv(t, bin, []string{"TPP_HOME=" + home}, "uninstall", "--config-dir", cfg, "--dry-run")
	if code != 0 {
		t.Fatalf("uninstall --dry-run = %d, want 0\n%s", code, out)
	}
	if !strings.Contains(out, "[remove]") {
		t.Fatalf("dry-run output missing the classified plan:\n%s", out)
	}
	stateAfter, _ := os.ReadFile(statePath)
	settingsAfter, _ := os.ReadFile(settingsPath)
	if string(stateBefore) != string(stateAfter) {
		t.Fatal("dry run changed state.json")
	}
	if string(settingsBefore) != string(settingsAfter) {
		t.Fatal("dry run changed settings.json")
	}
	for _, entry := range skills {
		if entry.Name() == "unrelated" {
			continue // the foreign directory never had a SKILL.md
		}
		if _, err := os.Stat(filepath.Join(cfg, "skills", entry.Name(), "SKILL.md")); err != nil {
			t.Fatalf("dry run removed skill %s: %v", entry.Name(), err)
		}
	}

	out, code = runCLIEnv(t, bin, []string{"TPP_HOME=" + home}, "uninstall", "--config-dir", cfg)
	if code != 0 {
		t.Fatalf("uninstall = %d, want 0\n%s", code, out)
	}
	after, err := os.ReadDir(filepath.Join(cfg, "skills"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range after {
		if !entry.IsDir() || entry.Name() == "unrelated" {
			continue
		}
		if _, err := os.Stat(filepath.Join(cfg, "skills", entry.Name(), "SKILL.md")); !os.IsNotExist(err) {
			t.Errorf("skill %s still installed: %v", entry.Name(), err)
		}
	}
	if got, err := os.ReadFile(foreign); err != nil || string(got) != "keep me\n" {
		t.Errorf("foreign file changed: %v %q", err, got)
	}
	rawSettings, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawSettings), `"command"`) {
		t.Fatalf("gate still wired after uninstall:\n%s", rawSettings)
	}
	rawState, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	var afterState struct {
		Hosts map[string]json.RawMessage `json:"hosts"`
	}
	if err := json.Unmarshal(rawState, &afterState); err != nil {
		t.Fatal(err)
	}
	if len(afterState.Hosts) != 0 {
		t.Fatalf("hosts left in state: %v", afterState.Hosts)
	}
}

// A modified skill exits 1 with a refusal that names --force, and nothing is removed.
func TestCLIUninstallRefusesAModifiedSkillWithoutForce(t *testing.T) {
	bin := buildCLI(t)
	home := t.TempDir()
	cfg := t.TempDir()
	if out, code := runCLIEnv(t, bin, []string{"TPP_HOME=" + home}, "sync", "--config-dir", cfg); code != 0 {
		t.Fatalf("sync = %d\n%s", code, out)
	}
	skills, err := os.ReadDir(filepath.Join(cfg, "skills"))
	if err != nil || len(skills) == 0 {
		t.Fatalf("seeded install has no skills: %v", err)
	}
	target := filepath.Join(cfg, "skills", skills[0].Name(), "SKILL.md")
	if err := os.WriteFile(target, []byte("user edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	out, code := runCLIEnv(t, bin, []string{"TPP_HOME=" + home}, "uninstall", "--config-dir", cfg)
	if code != 1 {
		t.Fatalf("uninstall on a modified skill = %d, want 1\n%s", code, out)
	}
	if !strings.Contains(out, "--force") {
		t.Fatalf("refusal must name --force:\n%s", out)
	}
	if _, err := os.Stat(target); err != nil {
		t.Fatalf("refusal removed the modified file: %v", err)
	}
}

// unrecordedPiInstall leaves the Pi extension a sync installed in a temporary home with no state
// record of it, and returns that home, the CLI environment and the extension directory.
func unrecordedPiInstall(t *testing.T, bin string) (home string, env []string, ext string) {
	t.Helper()
	home = t.TempDir()
	tspHome := t.TempDir()
	env = []string{"HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, ".config"), "TPP_HOME=" + tspHome}
	if out, code := runCLIEnv(t, bin, env, "sync", "--hosts", "pi"); code != 0 {
		t.Fatalf("sync --hosts pi = %d\n%s", code, out)
	}
	if err := os.Remove(filepath.Join(tspHome, "state.json")); err != nil {
		t.Fatal(err)
	}
	return home, env, filepath.Join(home, ".pi", "agent", "extensions", "tpp")
}

func piModule(t *testing.T, ext string) string {
	t.Helper()
	modules, err := filepath.Glob(filepath.Join(ext, "tsp", "*.ts"))
	if err != nil || len(modules) == 0 {
		t.Fatalf("no extension modules under %s: %v", ext, err)
	}
	return modules[0]
}

func TestCLIUninstallRemovesAnUnrecordedPiExtensionWithoutConfigDir(t *testing.T) {
	bin := buildCLI(t)
	_, env, ext := unrecordedPiInstall(t, bin)
	entry, module := filepath.Join(ext, "index.ts"), piModule(t, ext)
	foreign := filepath.Join(ext, "tsp", "mine.ts")
	if err := os.WriteFile(foreign, []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	out, code := runCLIEnv(t, bin, env, "uninstall", "--dry-run")
	if code != 0 || !strings.Contains(out, entry) || !strings.Contains(out, module) || strings.Contains(out, foreign) {
		t.Fatalf("uninstall --dry-run = %d, want 0 naming only the shipped files\n%s", code, out)
	}
	for _, path := range []string{entry, module, foreign} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("dry run removed %s: %v", path, err)
		}
	}

	out, code = runCLIEnv(t, bin, env, "uninstall")
	if code != 0 {
		t.Fatalf("uninstall = %d, want 0\n%s", code, out)
	}
	for _, path := range []string{entry, module} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s still on disk: %v\n%s", path, err, out)
		}
	}
	if data, err := os.ReadFile(foreign); err != nil || string(data) != "mine\n" {
		t.Fatalf("foreign file = %q, %v", data, err)
	}
}

func TestCLIUninstallRefusesAnEditedUnrecordedPiModuleWithoutConfigDir(t *testing.T) {
	bin := buildCLI(t)
	home, env, ext := unrecordedPiInstall(t, bin)
	entry, module := filepath.Join(ext, "index.ts"), piModule(t, ext)
	edited := []byte("// user edit\n")
	if err := os.WriteFile(module, edited, 0o644); err != nil {
		t.Fatal(err)
	}

	want, wantCode := runCLIEnv(t, bin, env, "uninstall", "--config-dir", filepath.Join(home, ".claude"))
	out, code := runCLIEnv(t, bin, env, "uninstall")
	if wantCode != 1 || code != wantCode || out != want {
		t.Fatalf("uninstall = %d, want %d as with --config-dir\n%s\nwant:\n%s", code, wantCode, out, want)
	}
	if !strings.Contains(out, "--force") || !strings.Contains(out, module) {
		t.Fatalf("refusal must name the module and --force:\n%s", out)
	}
	if data, err := os.ReadFile(module); err != nil || string(data) != string(edited) {
		t.Fatalf("edited module = %q, %v", data, err)
	}
	if _, err := os.Stat(entry); err != nil {
		t.Fatalf("a refused run removed the entry: %v", err)
	}

	out, code = runCLIEnv(t, bin, env, "uninstall", "--force")
	if code != 0 || !strings.Contains(out, "backup") {
		t.Fatalf("uninstall --force = %d, want 0 reporting a backup\n%s", code, out)
	}
	for _, path := range []string{entry, module} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("--force left %s: %v", path, err)
		}
	}
}

func TestCLIUninstallWithoutAPiExtensionHasNothingToDo(t *testing.T) {
	bin := buildCLI(t)
	home := t.TempDir()
	env := []string{"HOME=" + home, "TPP_HOME=" + t.TempDir()}
	for _, piDir := range []bool{false, true} {
		if piDir {
			if err := os.MkdirAll(filepath.Join(home, ".pi", "agent", "extensions"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		out, code := runCLIEnv(t, bin, env, "uninstall")
		if code != 0 || !strings.Contains(out, "nothing to uninstall") {
			t.Fatalf("uninstall (pi dir %v) = %d\n%s", piDir, code, out)
		}
	}
}
