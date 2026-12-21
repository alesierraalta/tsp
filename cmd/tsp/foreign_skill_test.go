package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeForeignGoTestingSkill(t *testing.T, claudeDir string) (skillMDPath string, skillMDBytes []byte, extraPath string, extraBytes []byte) {
	t.Helper()
	skillDir := filepath.Join(claudeDir, "skills", "go-testing")
	if err := os.MkdirAll(filepath.Join(skillDir, "references"), 0o755); err != nil {
		t.Fatal(err)
	}
	skillMDPath = filepath.Join(skillDir, "SKILL.md")
	skillMDBytes = []byte("---\nname: go-testing\ndescription: \"Gentle AI go-testing\"\nmetadata:\n  author: \"gentleman-programming\"\n  version: \"1.0\"\n---\n\n# Gentle AI Go Testing\n")
	if err := os.WriteFile(skillMDPath, skillMDBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	extraPath = filepath.Join(skillDir, "references", "extra.md")
	extraBytes = []byte("foreign extra content\n")
	if err := os.WriteFile(extraPath, extraBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	return skillMDPath, skillMDBytes, extraPath, extraBytes
}

func TestForeignSkillLeftUntouchedBySyncAndSyncForce(t *testing.T) {
	home := syncTestHome(t)
	bin := buildCLI(t)
	claudeDir := filepath.Join(home, ".claude")
	skillMDPath, skillMDBytes, extraPath, extraBytes := writeForeignGoTestingSkill(t, claudeDir)

	out, code := runCLIWithHome(t, home, bin, "sync", "--config-dir", claudeDir)
	if code != 0 {
		t.Fatalf("sync exited %d:\n%s", code, out)
	}
	wantLine := "go-testing: another tool's skill (author gentleman-programming), left alone"
	if !strings.Contains(out, wantLine) {
		t.Fatalf("sync output missing %q:\n%s", wantLine, out)
	}
	if strings.Contains(out, "modified:") {
		t.Fatalf("sync output unexpectedly reported modified:\n%s", out)
	}
	gotMD, err := os.ReadFile(skillMDPath)
	if err != nil || !bytes.Equal(gotMD, skillMDBytes) {
		t.Fatalf("foreign SKILL.md changed after sync (err=%v)", err)
	}
	gotExtra, err := os.ReadFile(extraPath)
	if err != nil || !bytes.Equal(gotExtra, extraBytes) {
		t.Fatalf("foreign extra.md changed after sync (err=%v)", err)
	}

	out, code = runCLIWithHome(t, home, bin, "sync", "--force", "--config-dir", claudeDir)
	if code != 0 {
		t.Fatalf("sync --force exited %d:\n%s", code, out)
	}
	if !strings.Contains(out, wantLine) {
		t.Fatalf("sync --force output missing %q:\n%s", wantLine, out)
	}
	gotMD, err = os.ReadFile(skillMDPath)
	if err != nil || !bytes.Equal(gotMD, skillMDBytes) {
		t.Fatalf("foreign SKILL.md changed after sync --force (err=%v)", err)
	}
	gotExtra, err = os.ReadFile(extraPath)
	if err != nil || !bytes.Equal(gotExtra, extraBytes) {
		t.Fatalf("foreign extra.md changed after sync --force (err=%v)", err)
	}
}

func TestForeignSkillReportedInformationalAndHealthyByDoctor(t *testing.T) {
	home := syncTestHome(t)
	bin := buildCLI(t)
	claudeDir := filepath.Join(home, ".claude")
	skillMDPath, skillMDBytes, _, _ := writeForeignGoTestingSkill(t, claudeDir)

	out, code := runCLIWithHome(t, home, bin, "sync", "--config-dir", claudeDir)
	if code != 0 {
		t.Fatalf("sync exited %d:\n%s", code, out)
	}

	out, code = runCLIWithHome(t, home, bin, "doctor", "--config-dir", claudeDir)
	if code != 0 {
		t.Fatalf("doctor exited %d with foreign skill:\n%s", code, out)
	}
	wantLine := "another tool's skill (author gentleman-programming), left alone"
	if !strings.Contains(out, wantLine) {
		t.Fatalf("doctor output missing %q:\n%s", wantLine, out)
	}
	if strings.Contains(out, "go-testing                       installed, differs from the embedded version") {
		t.Fatalf("doctor output reported foreign skill as drift:\n%s", out)
	}
	gotMD, err := os.ReadFile(skillMDPath)
	if err != nil || !bytes.Equal(gotMD, skillMDBytes) {
		t.Fatalf("foreign SKILL.md changed after doctor (err=%v)", err)
	}
}

func TestForeignSkillOwnedEditedSkillStillModifiedAndForceReplacesWithBackup(t *testing.T) {
	home := syncTestHome(t)
	bin := buildCLI(t)
	claudeDir := filepath.Join(home, ".claude")

	out, code := runCLIWithHome(t, home, bin, "sync", "--config-dir", claudeDir)
	if code != 0 {
		t.Fatalf("initial sync exited %d:\n%s", code, out)
	}

	skillMDPath := filepath.Join(claudeDir, "skills", "go-testing", "SKILL.md")
	orig, err := os.ReadFile(skillMDPath)
	if err != nil {
		t.Fatal(err)
	}
	edited := append(append([]byte(nil), orig...), []byte("\n<!-- user edit -->\n")...)
	if err := os.WriteFile(skillMDPath, edited, 0o644); err != nil {
		t.Fatal(err)
	}

	out, code = runCLIWithHome(t, home, bin, "sync", "--config-dir", claudeDir)
	if code != 0 {
		t.Fatalf("sync after edit exited %d:\n%s", code, out)
	}
	if !strings.Contains(out, "modified: "+skillMDPath) {
		t.Fatalf("sync output missing modified line for %s:\n%s", skillMDPath, out)
	}

	out, code = runCLIWithHome(t, home, bin, "sync", "--force", "--config-dir", claudeDir)
	if code != 0 {
		t.Fatalf("sync --force after edit exited %d:\n%s", code, out)
	}
	if !strings.Contains(out, "replaced (snapshot at ") {
		t.Fatalf("sync --force output missing backup snapshot line:\n%s", out)
	}
	afterForce, err := os.ReadFile(skillMDPath)
	if err != nil || !bytes.Equal(afterForce, orig) {
		t.Fatalf("sync --force did not restore original SKILL.md (err=%v)", err)
	}
}

func TestForeignSkillWithoutAuthorTreatedAsUntracked(t *testing.T) {
	home := syncTestHome(t)
	bin := buildCLI(t)
	claudeDir := filepath.Join(home, ".claude")
	skillDir := filepath.Join(claudeDir, "skills", "go-testing")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	skillMDPath := filepath.Join(skillDir, "SKILL.md")
	if err := os.WriteFile(skillMDPath, []byte("---\nname: go-testing\ndescription: \"Local go-testing without author\"\n---\n\n# Local\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	out, code := runCLIWithHome(t, home, bin, "doctor", "--config-dir", claudeDir)
	if code == 0 {
		t.Fatalf("doctor exited 0 when hook is not wired:\n%s", out)
	}
	if !strings.Contains(out, "installed, differs from the embedded version") {
		t.Fatalf("doctor output missing drift line for authorless skill:\n%s", out)
	}
	if strings.Contains(out, "another tool's skill") {
		t.Fatalf("doctor unexpectedly treated authorless skill as foreign:\n%s", out)
	}

	out, code = runCLIWithHome(t, home, bin, "sync", "--config-dir", claudeDir)
	if code != 0 {
		t.Fatalf("sync exited %d:\n%s", code, out)
	}
	if !strings.Contains(out, "replaced (snapshot at ") {
		t.Fatalf("sync output missing backup snapshot line for authorless skill:\n%s", out)
	}
	if strings.Contains(out, "another tool's skill") {
		t.Fatalf("sync unexpectedly treated authorless skill as foreign:\n%s", out)
	}
}

func TestForeignSkillOverwrittenAfterInitialSync(t *testing.T) {
	home := syncTestHome(t)
	bin := buildCLI(t)
	claudeDir := filepath.Join(home, ".claude")
	opencodeDir := filepath.Join(home, ".config", "opencode")
	geminiDir := filepath.Join(home, ".gemini")
	tspHome := filepath.Join(home, ".tsp")
	run := func(args ...string) (string, int) {
		t.Helper()
		return runCLIEnv(t, bin, []string{"HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, ".config"), "TPP_HOME=" + tspHome, "CLAUDE_CONFIG_DIR=", "PI_CODING_AGENT_DIR="}, args...)
	}

	// The user installed tsp first, so state.json records go-testing on every host.
	if out, code := run("sync"); code != 0 {
		t.Fatalf("initial sync exited %d:\n%s", code, out)
	}

	foreignBody := []byte("---\nname: go-testing\ndescription: \"Gentle AI go-testing\"\nmetadata:\n  author: \"gentleman-programming\"\n  version: \"1.0\"\n---\n\n# Gentle AI Go Testing\n")
	var foreignPaths []string
	for _, dir := range []string{claudeDir, opencodeDir, geminiDir} {
		p := filepath.Join(dir, "skills", "go-testing", "SKILL.md")
		// Another tool later replaced the copy tsp had installed.
		if err := os.WriteFile(p, foreignBody, 0o644); err != nil {
			t.Fatal(err)
		}
		foreignPaths = append(foreignPaths, p)
	}
	wantDigest := sha256.Sum256(foreignBody)
	assertForeignUntouched := func(t *testing.T, step string) {
		t.Helper()
		for _, p := range foreignPaths {
			got, err := os.ReadFile(p)
			if err != nil {
				t.Fatalf("%s: read %s: %v", step, p, err)
			}
			if sha256.Sum256(got) != wantDigest {
				t.Fatalf("%s: %s changed (sha256 %x, want %x)", step, p, sha256.Sum256(got), wantDigest)
			}
		}
	}
	assertNoBackup := func(t *testing.T, step string) {
		t.Helper()
		if entries := backupEntries(t, tspHome); len(entries) > 0 {
			t.Fatalf("%s: a backup snapshot was written for a foreign skill: %v", step, entries)
		}
	}

	wantLine := "go-testing: another tool's skill (author gentleman-programming), left alone"

	out, code := run("sync")
	if code != 0 {
		t.Fatalf("sync exited %d:\n%s", code, out)
	}
	if !strings.Contains(out, wantLine) {
		t.Fatalf("sync output missing %q:\n%s", wantLine, out)
	}
	if !strings.Contains(out, "foreign-skill=1") {
		t.Fatalf("sync output missing foreign-skill=1 in plan:\n%s", out)
	}
	if strings.Contains(out, "modified:") {
		t.Fatalf("sync output unexpectedly reported modified:\n%s", out)
	}
	assertForeignUntouched(t, "sync")
	assertNoBackup(t, "sync")

	out, code = run("sync", "--force")
	if code != 0 {
		t.Fatalf("sync --force exited %d:\n%s", code, out)
	}
	if !strings.Contains(out, wantLine) {
		t.Fatalf("sync --force output missing %q:\n%s", wantLine, out)
	}
	if strings.Contains(out, "replaced (snapshot at ") {
		t.Fatalf("sync --force unexpectedly backed up/replaced foreign skill:\n%s", out)
	}
	assertForeignUntouched(t, "sync --force")
	assertNoBackup(t, "sync --force")

	out, code = run("doctor")
	if code != 0 {
		t.Fatalf("doctor exited %d:\n%s", code, out)
	}
	if !strings.Contains(out, "another tool's skill (author gentleman-programming), left alone") {
		t.Fatalf("doctor output missing foreign skill line:\n%s", out)
	}
	if strings.Contains(out, "modified since install") {
		t.Fatalf("doctor hosts block unexpectedly reported modified since install:\n%s", out)
	}
	if !strings.Contains(out, "healthy") {
		t.Fatalf("doctor did not report a healthy install:\n%s", out)
	}
	assertForeignUntouched(t, "doctor")

	for _, args := range [][]string{
		{"repair", "--dry-run"},
		{"repair"},
	} {
		out, code = run(args...)
		if code != 0 {
			t.Fatalf("%v exited %d:\n%s", args, code, out)
		}
		if !strings.Contains(out, "already healthy") {
			t.Fatalf("%v output missing 'already healthy':\n%s", args, out)
		}
		assertForeignUntouched(t, fmt.Sprint(args))
	}
	assertNoBackup(t, "repair")
}

// A skill tsp installed earlier and another tool (or a user renaming the author) has since
// overwritten is still foreign, but the line has to explain why its updates stopped.
func TestForeignSkillRecordedEarlierExplainsWhyUpdatesStopped(t *testing.T) {
	home := syncTestHome(t)
	bin := buildCLI(t)
	tspHome := filepath.Join(home, ".tsp")
	run := func(args ...string) (string, int) {
		t.Helper()
		return runCLIEnv(t, bin, []string{"HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, ".config"), "TPP_HOME=" + tspHome, "CLAUDE_CONFIG_DIR=", "PI_CODING_AGENT_DIR="}, args...)
	}
	if out, code := run("sync"); code != 0 {
		t.Fatalf("initial sync exited %d:\n%s", code, out)
	}

	skillMD := filepath.Join(home, ".claude", "skills", "test-strategy", "SKILL.md")
	foreignBody := []byte("---\nname: test-strategy\ndescription: \"Renamed by its user\"\nmetadata:\n  author: \"jane-user\"\n---\n\n# Renamed\n")
	if err := os.WriteFile(skillMD, foreignBody, 0o644); err != nil {
		t.Fatal(err)
	}
	wantDigest := sha256.Sum256(foreignBody)
	wantLine := "test-strategy: another tool's skill (author jane-user), left alone; tsp installed it earlier: remove the directory and run tsp sync to restore tsp's copy"

	for _, args := range [][]string{{"sync"}, {"sync", "--force"}, {"doctor"}} {
		out, code := run(args...)
		if code != 0 {
			t.Fatalf("%v exited %d:\n%s", args, code, out)
		}
		if !strings.Contains(out, wantLine) {
			t.Fatalf("%v output missing %q:\n%s", args, wantLine, out)
		}
		got, err := os.ReadFile(skillMD)
		if err != nil || sha256.Sum256(got) != wantDigest {
			t.Fatalf("%v changed the foreign SKILL.md (err=%v)", args, err)
		}
	}

	if entries := backupEntries(t, tspHome); len(entries) > 0 {
		t.Fatalf("a backup snapshot was written for a foreign skill: %v", entries)
	}
}

// A same-named skill nobody recorded keeps the plain line: there is no earlier install to explain.
func TestForeignSkillNeverRecordedKeepsThePlainLine(t *testing.T) {
	home := syncTestHome(t)
	bin := buildCLI(t)
	skillDir := filepath.Join(home, ".claude", "skills", "go-testing")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	foreignBody := []byte("---\nname: go-testing\ndescription: \"Gentle AI go-testing\"\nmetadata:\n  author: \"gentleman-programming\"\n---\n\n# Gentle AI Go Testing\n")
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), foreignBody, 0o644); err != nil {
		t.Fatal(err)
	}

	out, code := runCLIEnv(t, bin, []string{"HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, ".config"), "CLAUDE_CONFIG_DIR=", "PI_CODING_AGENT_DIR="}, "sync")
	if code != 0 {
		t.Fatalf("sync exited %d:\n%s", code, out)
	}
	wantLine := "go-testing: another tool's skill (author gentleman-programming), left alone\n"
	if !strings.Contains(out, wantLine) {
		t.Fatalf("sync output missing %q:\n%s", wantLine, out)
	}
	if strings.Contains(out, "tsp installed it earlier") {
		t.Fatalf("sync explained an earlier install it has no record of:\n%s", out)
	}
}

// backupEntries lists the snapshot directories in a state root's backup store. The store lives
// beside state.json ($TPP_HOME/backups), not under the config directory passed to --config-dir.
func backupEntries(t *testing.T, stateRoot string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(stateRoot, "backups"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatalf("read backup store under %s: %v", stateRoot, err)
	}
	var dirs []string
	for _, entry := range entries {
		if entry.IsDir() {
			dirs = append(dirs, entry.Name())
		}
	}
	return dirs
}

// A dry run prints the plan's action for changes, but a foreign skill already gets one human line:
// the raw action would say the same thing twice, once in digests and once in words.
func TestForeignSkillDryRunPrintsOneLine(t *testing.T) {
	home := syncTestHome(t)
	bin := buildCLI(t)
	claudeDir := filepath.Join(home, ".claude")
	writeForeignGoTestingSkill(t, claudeDir)

	out, code := runCLIEnv(t, bin, []string{
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"TPP_HOME=" + filepath.Join(home, ".tsp"),
		"CLAUDE_CONFIG_DIR=",
		"PI_CODING_AGENT_DIR=",
	}, "sync", "--dry-run", "--config-dir", claudeDir)
	if code != 0 {
		t.Fatalf("sync --dry-run exited %d:\n%s", code, out)
	}
	wantLine := "go-testing: another tool's skill (author gentleman-programming), left alone"
	if got := strings.Count(out, wantLine); got != 1 {
		t.Fatalf("dry run printed the foreign line %d times, want once:\n%s", got, out)
	}
	if strings.Contains(out, "[foreign-skill]") {
		t.Fatalf("dry run printed the raw foreign-skill action beside the human line:\n%s", out)
	}
}
