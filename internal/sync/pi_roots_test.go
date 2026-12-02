package sync

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/alesierraalta/tsp/internal/manifest"
	"github.com/alesierraalta/tsp/internal/state"
)

// Pi keeps extensions and skills in two roots, and a user may own a directory in one root named like a component
// that tsp installed in the other. Only paths tsp recorded can ever be orphans, so such a directory stays foreign:
// a sync never classifies it as an orphan and an uninstall, even with --orphans and --force, leaves it on disk.
func TestPiUserDirectoriesNamedLikeComponentsSurviveSyncAndUninstall(t *testing.T) {
	t.Setenv("TPP_HOME", t.TempDir())
	home := t.TempDir()
	host := PiHost(home)
	if _, err := SyncHosts([]Host{host}, bin, Options{}); err != nil {
		t.Fatal(err)
	}
	userFiles := map[string]string{
		filepath.Join(host.SkillsDir, "test-strategy", "index.ts"): "export default function mine() {}\n",
		filepath.Join(host.SkillRoot, "tpp", "SKILL.md"):           "---\nname: tpp\n---\nmine\n",
	}
	for path, body := range userFiles {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	report, err := SyncHosts([]Host{host}, bin, Options{})
	if err != nil {
		t.Fatal(err)
	}
	got := hostReport(t, report, "pi")
	for path := range userFiles {
		if contains(got.Orphans, path) || !contains(got.Foreign, path) {
			t.Fatalf("%s: orphans %v, foreign %v; want it reported foreign and never as an orphan", path, got.Orphans, got.Foreign)
		}
	}

	if _, err := Uninstall(UninstallOptions{Orphans: true, Force: true}); err != nil {
		t.Fatal(err)
	}
	for path, body := range userFiles {
		if data, err := os.ReadFile(path); err != nil || string(data) != body {
			t.Fatalf("uninstall touched the user's %s: %q, %v", path, data, err)
		}
	}
}

// A recorded orphan is labelled with its component only when the path sits under the root that component's kind
// installs into; a name that matches a component of the other kind is not that component's file.
func TestPiOrphanLabelsRespectTheRootOfEachComponentKind(t *testing.T) {
	host := PiHost(t.TempDir())
	installed := state.HostState{Components: []string{"tpp", "test-strategy"}}
	kinds := map[string]manifest.Kind{"tpp": manifest.KindExtension, "test-strategy": manifest.KindSkill}
	for path, want := range map[string]string{
		filepath.Join(host.SkillsDir, "tpp", "old.ts"):             "tpp",
		filepath.Join(host.SkillRoot, "test-strategy", "old.md"):   "test-strategy",
		filepath.Join(host.SkillRoot, "tpp", "SKILL.md"):           "",
		filepath.Join(host.SkillsDir, "test-strategy", "index.ts"): "",
	} {
		if got := orphanComponent(host, installed, path, kinds); got != want {
			t.Errorf("orphanComponent(%s) = %q, want %q", path, got, want)
		}
	}
}
