package main

import (
	"bytes"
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
