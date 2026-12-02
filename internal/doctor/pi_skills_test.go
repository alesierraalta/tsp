package doctor

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alesierraalta/tsp/internal/assets"
)

// Pi discovers skills from its own skill root, which shadows the same name elsewhere. A Pi with the
// extension but missing or stale skills cannot run `haz el TSP` as this build ships it, so doctor names
// that state instead of calling the host healthy.
func TestPiSkillsMissingOrStaleAreAProblemOnceTheExtensionIsInstalled(t *testing.T) {
	home := t.TempDir()
	extension := filepath.Join(home, ".pi", "agent", "extensions", "tpp", "index.ts")
	shipped, err := fs.ReadFile(assets.Hosts(), "pi/tsp.ts")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(extension), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(extension, shipped, 0o644); err != nil {
		t.Fatal(err)
	}

	problems := HostProblems(HostInventory(home, ""))
	if len(problems) != 1 || !strings.Contains(problems[0], "pi skills missing") || !strings.Contains(problems[0], "tsp sync --hosts pi") {
		t.Fatalf("problems with the extension but no skills = %q, want one pi skills missing problem naming the fix", problems)
	}

	skillRoot := filepath.Join(home, ".pi", "agent", "skills")
	for _, name := range assets.SkillNames() {
		installSkill(t, skillRoot, name)
	}
	if problems := HostProblems(HostInventory(home, "")); len(problems) != 0 {
		t.Fatalf("problems after a full pi install = %q, want none", problems)
	}

	removed := filepath.Join(skillRoot, "breakcheck", "SKILL.md")
	saved, err := os.ReadFile(removed)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(removed); err != nil {
		t.Fatal(err)
	}
	problems = HostProblems(HostInventory(home, ""))
	if len(problems) != 1 || !strings.Contains(problems[0], "pi skills missing") || !strings.Contains(problems[0], "breakcheck") {
		t.Fatalf("problems with one pi skill removed = %q, want one problem naming breakcheck", problems)
	}
	if err := os.WriteFile(removed, saved, 0o644); err != nil {
		t.Fatal(err)
	}

	stale := filepath.Join(skillRoot, "test-strategy", "SKILL.md")
	if err := os.WriteFile(stale, []byte("older build\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	problems = HostProblems(HostInventory(home, ""))
	if len(problems) != 1 || !strings.Contains(problems[0], "pi skills differ") || !strings.Contains(problems[0], "test-strategy") ||
		!strings.Contains(problems[0], "--force") {
		t.Fatalf("problems with a stale pi skill = %q, want one pi skills differ problem naming test-strategy and --force for an edited copy", problems)
	}
}

// Without the opt-in extension, Pi has not asked for TSP: an absent skill root is not a problem.
func TestPiWithoutTheExtensionOwesNoSkills(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".pi"), 0o755); err != nil {
		t.Fatal(err)
	}
	if problems := HostProblems(HostInventory(home, "")); len(problems) != 0 {
		t.Fatalf("problems for a pi without the extension = %q, want none", problems)
	}
}
