package main

import (
	"crypto/sha256"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/state"
)

// snapshotTree hashes every file under root, so "untouched" means byte-identical, not merely
// still present.
func snapshotTree(t *testing.T, root string) map[string][sha256.Size]byte {
	t.Helper()
	files := map[string][sha256.Size]byte{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		files[rel] = sha256.Sum256(data)
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot %s: %v", root, err)
	}
	return files
}

// A skill another tool owns may sit on paths state still records. Uninstall, with or without
// --force/--orphans, must leave the whole directory as it is: the recorded paths inside it are
// that tool's content now, not tsp's to delete.
func TestUninstallLeavesAForeignSkillDirectoryAlone(t *testing.T) {
	home := syncTestHome(t)
	bin := buildCLI(t)
	tspHome := filepath.Join(home, ".tsp")
	env := []string{
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"TPP_HOME=" + tspHome,
	}
	run := func(args ...string) (string, int) {
		t.Helper()
		return runCLIEnv(t, bin, env, args...)
	}
	if out, code := run("sync"); code != 0 {
		t.Fatalf("initial sync exited %d:\n%s", code, out)
	}

	foreignBody := []byte("---\nname: go-testing\ndescription: \"Gentle AI go-testing\"\nmetadata:\n  author: \"gentleman-programming\"\n---\n\n# Gentle AI Go Testing\n")
	dirs := []string{
		filepath.Join(home, ".claude", "skills", "go-testing"),
		filepath.Join(home, ".config", "opencode", "skills", "go-testing"),
		filepath.Join(home, ".gemini", "skills", "go-testing"),
	}
	for _, dir := range dirs {
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), foreignBody, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	before := make([]map[string][sha256.Size]byte, len(dirs))
	for i, dir := range dirs {
		before[i] = snapshotTree(t, dir)
	}

	wantLine := "go-testing: another tool's skill (author gentleman-programming), left alone"
	for _, args := range [][]string{
		{"uninstall"},
		{"uninstall", "--force"},
		{"uninstall", "--orphans", "--force"},
	} {
		out, code := run(args...)
		if code != 0 {
			t.Fatalf("%v exited %d:\n%s", args, code, out)
		}
		if got := strings.Count(out, wantLine); got != 1 {
			t.Fatalf("%v printed the foreign line %d times, want once:\n%s", args, got, out)
		}
		for i, dir := range dirs {
			if after := snapshotTree(t, dir); !reflect.DeepEqual(after, before[i]) {
				t.Fatalf("%v changed the foreign skill directory %s:\nbefore %v\nafter  %v", args, dir, before[i], after)
			}
		}
		if strings.Contains(out, "removed "+filepath.Join(dirs[0], "SKILL.md")) {
			t.Fatalf("%v reported removing the foreign SKILL.md:\n%s", args, out)
		}
	}

	entries, err := os.ReadDir(filepath.Join(tspHome, "backups"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read backup store: %v", err)
	}
	if len(entries) > 0 {
		t.Fatalf("uninstall snapshotted a foreign skill: %v", entries)
	}
}

// An orphaned skill directory another tool owns is reported as that tool's skill, not as tsp's
// orphan: --orphans must not turn a foreign directory into a list of recorded files to delete.
func TestUninstallLeavesAnOrphanedForeignSkillAlone(t *testing.T) {
	home := syncTestHome(t)
	bin := buildCLI(t)
	tspHome := filepath.Join(home, ".tsp")
	claudeDir := filepath.Join(home, ".claude")
	skillDir := filepath.Join(claudeDir, "skills", "ghost-skill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	foreign := []byte("---\nname: ghost-skill\nmetadata:\n  author: \"jane-user\"\n---\n\n# Another tool's copy\n")
	skillMD := filepath.Join(skillDir, "SKILL.md")
	if err := os.WriteFile(skillMD, foreign, 0o644); err != nil {
		t.Fatal(err)
	}
	before := snapshotTree(t, skillDir)

	body, err := json.Marshal(state.State{
		SchemaVersion:    1,
		InstalledVersion: "test",
		Hosts: map[string]state.HostState{
			"claude": {
				ConfigDir:  claudeDir,
				Components: []string{"ghost-skill"},
				Assets:     map[string]state.AssetRecord{skillMD: {SHA256: "an-old-digest", Mode: 0o644, FromVersion: "0.1"}},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(tspHome, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tspHome, "state.json"), body, 0o644); err != nil {
		t.Fatal(err)
	}

	out, code := runCLIEnv(t, bin, []string{
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"TPP_HOME=" + tspHome,
	}, "uninstall", "--orphans", "--force")
	if code != 0 {
		t.Fatalf("uninstall --orphans --force exited %d:\n%s", code, out)
	}
	wantLine := "ghost-skill: another tool's skill (author jane-user), left alone"
	if got := strings.Count(out, wantLine); got != 1 {
		t.Fatalf("uninstall printed the foreign line %d times, want once:\n%s", got, out)
	}
	if strings.Contains(out, "orphan:") {
		t.Fatalf("uninstall called the foreign skill an orphan:\n%s", out)
	}
	if strings.Contains(out, "ghost-skill/SKILL.md") {
		t.Fatalf("uninstall planned to remove the foreign skill's file:\n%s", out)
	}
	if after := snapshotTree(t, skillDir); !reflect.DeepEqual(after, before) {
		t.Fatalf("uninstall changed the foreign skill directory:\nbefore %v\nafter  %v", before, after)
	}
}
