package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A report command must not move the user's state root: doctor reads the legacy root where it is
// and creates nothing.
func TestDoctorLeavesALegacyStateRootAlone(t *testing.T) {
	home := syncTestHome(t)
	bin := buildCLI(t)
	cfgDir := filepath.Join(home, ".claude")
	configRoot := filepath.Join(home, ".config")
	legacy := filepath.Join(configRoot, "tpp")
	if err := os.MkdirAll(legacy, 0o755); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(legacy, "state.json")
	body := []byte(`{"schemaVersion":1,"installedVersion":"test","hosts":{"claude":{"configDir":"` + cfgDir + `","components":["go-testing"],"assets":{}}}}`)
	if err := os.WriteFile(statePath, body, 0o644); err != nil {
		t.Fatal(err)
	}

	out, code := runCLIEnv(t, bin, []string{
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + configRoot,
		"TSP_HOME=",
		"TPP_HOME=",
		"RDD_PLUS_HOME=",
	}, "doctor", "--config-dir", cfgDir)
	if !strings.Contains(out, "tsp doctor") {
		t.Fatalf("doctor did not report (exit %d):\n%s", code, out)
	}

	info, err := os.Lstat(legacy)
	if err != nil {
		t.Fatalf("doctor removed the legacy state root %s: %v\n%s", legacy, err, out)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		t.Fatalf("doctor turned the legacy state root %s into a symlink:\n%s", legacy, out)
	}
	current := filepath.Join(configRoot, "tsp")
	if _, err := os.Lstat(current); !os.IsNotExist(err) {
		t.Fatalf("doctor created the migrated state root %s (err=%v):\n%s", current, err, out)
	}
	got, err := os.ReadFile(statePath)
	if err != nil || !bytes.Equal(got, body) {
		t.Fatalf("doctor rewrote %s (err=%v)", statePath, err)
	}
}

// The "installed earlier" suffix has to come from the host doctor is checking, not always Claude,
// so --config-dir aimed at another host matches what sync reports for that host.
func TestDoctorReadsTheStateOfTheHostItChecks(t *testing.T) {
	home := syncTestHome(t)
	bin := buildCLI(t)
	tspHome := filepath.Join(home, ".tsp")
	cfgDir := filepath.Join(home, ".config", "opencode")
	skillMD := filepath.Join(cfgDir, "skills", "test-strategy", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(skillMD), 0o755); err != nil {
		t.Fatal(err)
	}
	foreign := []byte("---\nname: test-strategy\ndescription: \"Renamed\"\nmetadata:\n  author: \"jane-user\"\n---\n\n# Renamed\n")
	if err := os.WriteFile(skillMD, foreign, 0o644); err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"schemaVersion":1,"installedVersion":"test","hosts":{"opencode":{"configDir":"` + cfgDir + `","components":["test-strategy"],"assets":{"` + skillMD + `":{"sha256":"old","mode":420,"fromVersion":"0.1"}}}}}`)
	if err := os.MkdirAll(tspHome, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tspHome, "state.json"), body, 0o644); err != nil {
		t.Fatal(err)
	}

	out, _ := runCLIEnv(t, bin, []string{
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"TPP_HOME=" + tspHome,
	}, "doctor", "--config-dir", cfgDir)
	want := "test-strategy: another tool's skill (author jane-user), left alone; tsp installed it earlier"
	if !strings.Contains(out, want) {
		t.Fatalf("doctor did not read the opencode record:\n%s", out)
	}
}
