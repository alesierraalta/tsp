package sync

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	root "github.com/alesierraalta/tsp/assets"
	"github.com/alesierraalta/tsp/internal/assets"
	"github.com/alesierraalta/tsp/internal/state"
)

const bin = "/opt/tools/tpp"

func readSettings(t *testing.T, cfg string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(cfg, "settings.json"))
	if err != nil {
		t.Fatalf("settings.json: %v", err)
	}
	var s map[string]any
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatalf("settings.json is not JSON: %v", err)
	}
	return s
}

func stopCommands(t *testing.T, s map[string]any) []string {
	t.Helper()
	var out []string
	hooks, _ := s["hooks"].(map[string]any)
	stop, _ := hooks["Stop"].([]any)
	for _, e := range stop {
		entry := e.(map[string]any)
		for _, h := range entry["hooks"].([]any) {
			out = append(out, h.(map[string]any)["command"].(string))
		}
	}
	return out
}

func mustAbs(t *testing.T, path string) string {
	t.Helper()
	absolute, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	return absolute
}

func TestSyncFreshConfigDir(t *testing.T) {
	t.Setenv("TPP_HOME", t.TempDir())
	cfg := t.TempDir()
	report, err := Sync(cfg, bin, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Written) != len(assets.SkillNames()) {
		t.Fatalf("written %d skills, want %d", len(report.Written), len(assets.SkillNames()))
	}
	for _, name := range assets.SkillNames() {
		if _, err := os.Stat(filepath.Join(cfg, "skills", name, "SKILL.md")); err != nil {
			t.Errorf("skill %s not installed: %v", name, err)
		}
	}
	if !report.SettingsChanged {
		t.Fatal("settings should be created on a fresh dir")
	}
	cmds := stopCommands(t, readSettings(t, cfg))
	if len(cmds) != 1 || cmds[0] != HookCommand(bin) {
		t.Fatalf("stop hooks = %q, want exactly %q", cmds, HookCommand(bin))
	}
}

func TestSyncPreservesExistingHooksAndSettings(t *testing.T) {
	t.Setenv("TPP_HOME", t.TempDir())
	cfg := t.TempDir()
	existing := `{
  "model": "opus",
  "hooks": {
    "PreToolUse": [{"matcher": "Bash", "hooks": [{"type": "command", "command": "rtk hook claude"}]}],
    "Stop": [{"matcher": "", "hooks": [{"type": "command", "command": "gentle-ai review stop-hook --agent claude-code", "timeout": 60}]}]
  }
}`
	if err := os.WriteFile(filepath.Join(cfg, "settings.json"), []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Sync(cfg, bin, Options{}); err != nil {
		t.Fatal(err)
	}
	s := readSettings(t, cfg)
	if s["model"] != "opus" {
		t.Errorf("unrelated setting lost: model=%v", s["model"])
	}
	pre, _ := s["hooks"].(map[string]any)["PreToolUse"].([]any)
	if len(pre) != 1 {
		t.Errorf("PreToolUse hooks lost: %v", pre)
	}
	cmds := stopCommands(t, s)
	if len(cmds) != 2 || cmds[0] != "gentle-ai review stop-hook --agent claude-code" || cmds[1] != HookCommand(bin) {
		t.Fatalf("stop hooks = %q", cmds)
	}
}

func TestSyncIsIdempotent(t *testing.T) {
	t.Setenv("TPP_HOME", t.TempDir())
	cfg := t.TempDir()
	if _, err := Sync(cfg, bin, Options{}); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(cfg, "settings.json"))
	report, err := Sync(cfg, bin, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Written) != 0 || len(report.Unchanged) != len(assets.SkillNames()) {
		t.Fatalf("second run wrote %v, unchanged %d", report.Written, len(report.Unchanged))
	}
	if report.SettingsChanged {
		t.Fatal("second run must not change settings")
	}
	after, _ := os.ReadFile(filepath.Join(cfg, "settings.json"))
	if string(before) != string(after) {
		t.Fatal("settings.json bytes changed on an idempotent run")
	}
	if len(stopCommands(t, readSettings(t, cfg))) != 1 {
		t.Fatal("gate hook duplicated")
	}
}

func TestSyncBacksUpADifferingSkill(t *testing.T) {
	t.Setenv("TPP_HOME", t.TempDir())
	cfg := t.TempDir()
	if _, err := Sync(cfg, bin, Options{}); err != nil {
		t.Fatal(err)
	}
	name := assets.SkillNames()[0]
	skillMD := filepath.Join(cfg, "skills", name, "SKILL.md")
	if err := os.WriteFile(skillMD, []byte("local edit\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(skillMD, 0o600); err != nil {
		t.Fatal(err)
	}
	report, err := Sync(cfg, bin, Options{Force: true})
	if err != nil {
		t.Fatal(err)
	}
	backup, ok := report.BackedUp[name]
	if !ok {
		t.Fatalf("expected %s to be backed up; report %+v", name, report)
	}
	var manifest backupManifest
	data, err := os.ReadFile(filepath.Join(backup, "manifest.json"))
	if err != nil || json.Unmarshal(data, &manifest) != nil {
		t.Fatalf("backup manifest: %v", err)
	}
	if manifest.FileCount != 1 || len(manifest.Entries) != 1 {
		t.Fatalf("manifest entries = %+v", manifest.Entries)
	}
	entry := manifest.Entries[0]
	if entry.OriginalPath != mustAbs(t, skillMD) || entry.Mode != 0o600 {
		t.Fatalf("manifest entry = %+v", entry)
	}
	saved, err := os.ReadFile(filepath.Join(backup, filepath.FromSlash(entry.SnapshotPath)))
	if err != nil || string(saved) != "local edit\n" {
		t.Fatalf("backup does not hold the local edit: %v %q", err, saved)
	}
	restored, _ := os.ReadFile(skillMD)
	if string(restored) == "local edit\n" {
		t.Fatal("skill was not replaced with the embedded version")
	}
	if strings.Contains(backup, filepath.Join("skills", ".tpp-backup")) {
		t.Fatalf("backup dir %s still uses the retired per-host layout", backup)
	}
}

func TestSyncRefusesInvalidSettingsAndWritesNothing(t *testing.T) {
	t.Setenv("TPP_HOME", t.TempDir())
	cfg := t.TempDir()
	broken := []byte("{not json")
	if err := os.WriteFile(filepath.Join(cfg, "settings.json"), broken, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := Sync(cfg, bin, Options{})
	if err == nil {
		t.Fatal("expected an error on invalid settings.json")
	}
	if _, err := os.Stat(filepath.Join(cfg, "skills")); err == nil {
		t.Fatal("skills were written despite invalid settings")
	}
	after, _ := os.ReadFile(filepath.Join(cfg, "settings.json"))
	if string(after) != string(broken) {
		t.Fatal("settings.json was modified")
	}
}

// A report is printed before the error that explains a refusal, so it must not claim a state it never read:
// telling a reader the gate hook is `already wired` in a file the tool could not parse is a sentence about a
// file nobody looked at, and it sits one line above the refusal that says otherwise.
func TestSyncSaysNothingAboutTheHookInSettingsItCouldNotRead(t *testing.T) {
	t.Setenv("TPP_HOME", t.TempDir())
	cfg := t.TempDir()
	if err := os.WriteFile(filepath.Join(cfg, "settings.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	report, err := Sync(cfg, bin, Options{})
	if err == nil {
		t.Fatal("expected an error on invalid settings.json")
	}
	if got := report.String(); strings.Contains(got, "gate hook") {
		t.Fatalf("the report claims a hook state it never read:\n%s", got)
	}
}

func TestSyncDryRunWritesNothing(t *testing.T) {
	t.Setenv("TPP_HOME", t.TempDir())
	cfg := t.TempDir()
	report, err := Sync(cfg, bin, Options{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if !report.DryRun || len(report.Written) == 0 {
		t.Fatalf("dry-run report should plan writes: %+v", report)
	}
	if _, err := os.Stat(filepath.Join(cfg, "skills")); err == nil {
		t.Fatal("dry-run wrote skills")
	}
	if _, err := os.Stat(filepath.Join(cfg, "settings.json")); err == nil {
		t.Fatal("dry-run wrote settings.json")
	}
	if !strings.Contains(report.String(), "[dry-run]") {
		t.Fatal("report should be marked as dry-run")
	}
}

func TestSyncRemovesPreviousGateHooks(t *testing.T) {
	t.Setenv("TPP_HOME", t.TempDir())
	cfg := t.TempDir()
	existing := `{"hooks":{"Stop":[
  {"matcher":"","hooks":[{"type":"command","command":"gentle-ai review stop-hook --agent claude-code","timeout":60}]},
  {"matcher":"","hooks":[{"type":"command","command":"\"/home/u/.claude/hooks/testing-gate.mjs\"","timeout":30}]},
  {"matcher":"","hooks":[{"type":"command","command":"\"/home/u/.claude/hooks/bin/testing-gate\"","timeout":30}]},
  {"matcher":"","hooks":[{"type":"command","command":"\"/old/place/rdd-plus\" gate","timeout":30}]}
]}}`
	if err := os.WriteFile(filepath.Join(cfg, "settings.json"), []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}
	report, err := Sync(cfg, bin, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.RemovedHooks) != 3 {
		t.Fatalf("removed %d previous gate hooks, want 3: %q", len(report.RemovedHooks), report.RemovedHooks)
	}
	cmds := stopCommands(t, readSettings(t, cfg))
	if len(cmds) != 2 || cmds[0] != "gentle-ai review stop-hook --agent claude-code" || cmds[1] != HookCommand(bin) {
		t.Fatalf("stop hooks = %q", cmds)
	}
}

// Upgrading from rdd-plus to tpp rewrites the wired gate in place: one Stop entry for the new binary, no
// leftover for the old one, and a neighbour hook that only mentions the old name in its path survives.
func TestSyncRewritesALegacyGateHookToTheNewBinary(t *testing.T) {
	t.Setenv("TPP_HOME", t.TempDir())
	cfg := t.TempDir()
	existing := `{"hooks":{"Stop":[
  {"matcher":"","hooks":[{"type":"command","command":"\"/opt/rdd-plus-tools/notify\" gate","timeout":30}]},
  {"matcher":"","hooks":[{"type":"command","command":"\"/opt/tools/rdd-plus\" gate","timeout":30}]}
]}}`
	if err := os.WriteFile(filepath.Join(cfg, "settings.json"), []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}
	const tppBin = "/opt/tools/tpp"
	for i := 0; i < 2; i++ {
		if _, err := Sync(cfg, tppBin, Options{}); err != nil {
			t.Fatal(err)
		}
	}
	cmds := stopCommands(t, readSettings(t, cfg))
	want := []string{`"/opt/rdd-plus-tools/notify" gate`, HookCommand(tppBin)}
	if len(cmds) != len(want) || cmds[0] != want[0] || cmds[1] != want[1] {
		t.Fatalf("stop hooks = %q, want %q", cmds, want)
	}
}

// An install made by rdd-plus records its hook in state as wired, so a planner that only asks "is a hook
// wired?" never looks at settings again: the upgrade must still move the hook to the new binary.
func TestSyncRewiresATppGateToTspAndIsIdempotent(t *testing.T) {
	t.Setenv("TPP_HOME", t.TempDir())
	cfg := t.TempDir()
	const tspBin = "/opt/tools/tsp"
	if err := os.WriteFile(filepath.Join(cfg, "settings.json"), []byte(`{"hooks":{"Stop":[{"matcher":"","hooks":[{"type":"command","command":"/opt/tools/tpp gate","timeout":30}]}]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Sync(cfg, tspBin, Options{}); err != nil {
		t.Fatal(err)
	}
	first := readSettings(t, cfg)
	if got := stopCommands(t, first); len(got) != 1 || got[0] != HookCommand(tspBin) {
		t.Fatalf("first sync stop hooks = %q, want %q", got, HookCommand(tspBin))
	}
	if _, err := Sync(cfg, tspBin, Options{}); err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(readSettings(t, cfg))
	if err != nil {
		t.Fatal(err)
	}
	want, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("second sync changed settings: got %s, want %s", got, want)
	}
}

func TestSyncRewiresAHookThatStateRecordsForTheLegacyBinary(t *testing.T) {
	t.Setenv("TPP_HOME", t.TempDir())
	cfg := t.TempDir()
	const legacyBin, tppBin = "/opt/tools/rdd-plus", "/opt/tools/tpp"
	if _, err := Sync(cfg, legacyBin, Options{}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := Sync(cfg, tppBin, Options{}); err != nil {
			t.Fatal(err)
		}
	}
	cmds := stopCommands(t, readSettings(t, cfg))
	if len(cmds) != 1 || cmds[0] != HookCommand(tppBin) {
		t.Fatalf("stop hooks = %q, want only %q", cmds, HookCommand(tppBin))
	}
}

func TestIsPreviousGate(t *testing.T) {
	cases := []struct {
		cmd  string
		want bool
	}{
		{`"/home/u/.claude/hooks/testing-gate.mjs"`, true},
		{`"/home/u/.claude/hooks/bin/testing-gate"`, true},
		{`"/old/rdd-plus" gate`, true},
		{`/usr/local/bin/rdd-plus gate`, true},
		{`"/home/u/go/bin/tpp" gate`, true},
		{`"/opt/Program Files/tpp" gate`, true},
		// Only the executable's own name counts: a directory or a sibling tool that merely mentions the
		// product is somebody else's hook.
		{`"/opt/rdd-plus-tools/notify" gate`, false},
		{`"/home/u/rdd-plus/bin/other" gate`, false},
		{`"/home/u/go/bin/tpp" check`, false},
		{`gentle-ai review stop-hook --agent claude-code`, false},
		{`"/home/u/.claude/hooks/ctx-read-guard.mjs"`, false},
		{`some-other-tool gate`, false},
	}
	for _, c := range cases {
		t.Run(c.cmd, func(t *testing.T) {
			if got := isPreviousGate(c.cmd); got != c.want {
				t.Fatalf("isPreviousGate(%q) = %v, want %v", c.cmd, got, c.want)
			}
		})
	}
}

func testAllHosts(t *testing.T) []Host {
	t.Helper()
	t.Setenv("TPP_HOME", t.TempDir())
	home := t.TempDir()
	for _, dir := range []string{".claude", filepath.Join(".config", "opencode"), ".gemini", ".codex"} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return DiscoverHosts(home, "").Hosts
}

func hostReport(t *testing.T, report Report, name string) HostReport {
	t.Helper()
	for _, host := range report.Hosts {
		if host.Host.Name == name {
			return host
		}
	}
	t.Fatalf("report has no host %q: %+v", name, report.Hosts)
	return HostReport{}
}

func TestSyncInstallsIntoEveryDiscoveredHost(t *testing.T) {
	hosts := testAllHosts(t)
	report, err := SyncHosts(hosts, bin, Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, host := range hosts {
		if len(hostReport(t, report, host.Name).Written) != len(assets.SkillNames()) {
			t.Errorf("%s did not report every skill as written", host.Name)
		}
		for _, name := range assets.SkillNames() {
			if _, err := os.Stat(filepath.Join(host.SkillsDir, name, "SKILL.md")); err != nil {
				t.Errorf("%s skill %s not installed: %v", host.Name, name, err)
			}
		}
	}
}

func TestSyncBacksUpADifferingCopyPerHost(t *testing.T) {
	hosts := testAllHosts(t)
	name := assets.SkillNames()[0]
	for _, host := range hosts {
		target := filepath.Join(host.SkillsDir, name)
		if err := os.MkdirAll(target, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(target, "SKILL.md"), []byte("local edit\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	report, err := SyncHosts(hosts, bin, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var backup string
	for _, host := range hosts {
		current, ok := hostReport(t, report, host.Name).BackedUp[name]
		if !ok {
			t.Fatalf("%s has no central backup: %+v", host.Name, hostReport(t, report, host.Name))
		}
		if backup == "" {
			backup = current
		} else if current != backup {
			t.Fatalf("backup stores differ: %q and %q", backup, current)
		}
	}
	var manifest backupManifest
	data, err := os.ReadFile(filepath.Join(backup, "manifest.json"))
	if err != nil || json.Unmarshal(data, &manifest) != nil {
		t.Fatalf("backup manifest: %v", err)
	}
	if manifest.FileCount != len(hosts) {
		t.Fatalf("manifest file count = %d, want %d", manifest.FileCount, len(hosts))
	}
}

func TestSyncSkipsIdenticalCopiesPerHost(t *testing.T) {
	hosts := testAllHosts(t)
	if _, err := SyncHosts(hosts, bin, Options{}); err != nil {
		t.Fatal(err)
	}
	report, err := SyncHosts(hosts, bin, Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, host := range hosts {
		got := hostReport(t, report, host.Name)
		if len(got.Written) != 0 || len(got.Unchanged) != len(assets.SkillNames()) {
			t.Errorf("%s second run wrote %v, unchanged %d", host.Name, got.Written, len(got.Unchanged))
		}
	}
}

func TestSyncWiresTheGateOnlyOnHostsThatFireOne(t *testing.T) {
	hosts := testAllHosts(t)
	gated := map[string]bool{"claude": true, "gemini": true, "codex": true}
	before := map[string][]byte{}
	for _, host := range hosts {
		if gated[host.Name] {
			continue
		}
		path := filepath.Join(host.ConfigDir, "settings.json")
		before[host.Name] = []byte(`{"hooks":{"Stop":[{"hooks":[{"command":"keep me"}]}]}}`)
		if err := os.WriteFile(path, before[host.Name], 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := SyncHosts(hosts, bin, Options{}); err != nil {
		t.Fatal(err)
	}
	for _, host := range hosts {
		if gated[host.Name] {
			name := "settings.json"
			if host.Name == "codex" {
				name = "hooks.json"
			}
			raw, err := os.ReadFile(filepath.Join(host.ConfigDir, name))
			if err != nil {
				t.Fatalf("%s %s: %v", host.Name, name, err)
			}
			if !strings.Contains(string(raw), " gate") {
				t.Fatalf("%s %s carries no gate: %s", host.Name, name, raw)
			}
			continue
		}
		path := filepath.Join(host.ConfigDir, "settings.json")
		got, err := os.ReadFile(path)
		if err != nil || string(got) != string(before[host.Name]) {
			t.Fatalf("%s settings.json changed: %v %q", host.Name, err, got)
		}
	}
}

func backupDirs(t *testing.T, root string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, "backups"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var dirs []string
	for _, entry := range entries {
		if entry.IsDir() {
			dirs = append(dirs, entry.Name())
		}
	}
	return dirs
}

func TestSyncTwiceIsByteIdentical(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TPP_HOME", root)
	cfg := t.TempDir()
	if _, err := Sync(cfg, bin, Options{}); err != nil {
		t.Fatal(err)
	}
	stateBefore, err := os.ReadFile(filepath.Join(root, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	settingsBefore, err := os.ReadFile(filepath.Join(cfg, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	backupsBefore := backupDirs(t, root)
	report, err := Sync(cfg, bin, Options{})
	if err != nil {
		t.Fatal(err)
	}
	stateAfter, _ := os.ReadFile(filepath.Join(root, "state.json"))
	settingsAfter, _ := os.ReadFile(filepath.Join(cfg, "settings.json"))
	if string(stateBefore) != string(stateAfter) || string(settingsBefore) != string(settingsAfter) {
		t.Fatal("second sync changed state.json or settings.json bytes")
	}
	if report.StateWritten {
		t.Fatal("second sync unexpectedly wrote state")
	}
	backupsAfter := backupDirs(t, root)
	if strings.Join(backupsBefore, "\n") != strings.Join(backupsAfter, "\n") {
		t.Fatalf("backup directories changed: before=%v after=%v", backupsBefore, backupsAfter)
	}
}

func TestSyncRefusesAModifiedFileWithoutForce(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TPP_HOME", root)
	cfg := t.TempDir()
	if _, err := Sync(cfg, bin, Options{}); err != nil {
		t.Fatal(err)
	}
	name := assets.SkillNames()[0]
	path := filepath.Join(cfg, "skills", name, "SKILL.md")
	if err := os.WriteFile(path, []byte("user edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	withoutForce, err := Sync(cfg, bin, Options{})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	if string(got) != "user edit\n" {
		t.Fatal("sync without --force replaced the user edit")
	}
	if !contains(withoutForce.Modified, path) || !strings.Contains(withoutForce.String(), "warning: skipped") {
		t.Fatalf("modified file was not reported honestly: %+v\n%s", withoutForce.Modified, withoutForce.String())
	}
	if dirs := backupDirs(t, root); len(dirs) != 0 {
		t.Fatalf("refusal created backups: %v", dirs)
	}
	withForce, err := Sync(cfg, bin, Options{Force: true})
	if err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(path)
	if string(got) == "user edit\n" {
		t.Fatal("--force did not replace the user edit")
	}
	backup := withForce.BackedUp[name]
	if backup == "" {
		t.Fatal("--force did not report a central backup")
	}
	var manifest backupManifest
	data, _ := os.ReadFile(filepath.Join(backup, "manifest.json"))
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	if len(manifest.Entries) != 1 {
		t.Fatalf("manifest entries = %d, want 1", len(manifest.Entries))
	}
	snapshot, err := os.ReadFile(filepath.Join(backup, filepath.FromSlash(manifest.Entries[0].SnapshotPath)))
	if err != nil || string(snapshot) != "user edit\n" {
		t.Fatalf("snapshot = %q, err=%v", snapshot, err)
	}
}

func TestSyncLeavesForeignSkillsAlone(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TPP_HOME", root)
	cfg := t.TempDir()
	foreign := filepath.Join(cfg, "skills", "unrelated", "README.md")
	if err := os.MkdirAll(filepath.Dir(foreign), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(foreign, []byte("keep me\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	report, err := Sync(cfg, bin, Options{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(foreign)
	if err != nil || string(got) != "keep me\n" {
		t.Fatalf("foreign skill changed: %v %q", err, got)
	}
	if !contains(report.Foreign, foreign) {
		t.Fatalf("foreign path was not reported: %v", report.Foreign)
	}
}

func TestSyncWritesSettingsOnlyWhenTheyDiffer(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TPP_HOME", root)
	cfg := t.TempDir()
	if _, err := Sync(cfg, bin, Options{}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cfg, "settings.json")
	before, _ := os.ReadFile(path)
	infoBefore, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Sync(cfg, bin, Options{}); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(path)
	infoAfter, _ := os.Stat(path)
	if string(before) != string(after) || !infoBefore.ModTime().Equal(infoAfter.ModTime()) {
		t.Fatal("second sync rewrote settings.json")
	}
}

func TestSyncCreatesNoStateOnADryRun(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TPP_HOME", root)
	cfg := t.TempDir()
	report, err := Sync(cfg, bin, Options{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(report.String(), "[create]") {
		t.Fatalf("dry-run did not print plan classes:\n%s", report.String())
	}
	for _, path := range []string{
		filepath.Join(root, "state.json"),
		filepath.Join(cfg, "settings.json"),
		filepath.Join(cfg, "skills"),
		filepath.Join(root, "backups"),
	} {
		if _, err := os.Stat(path); err == nil {
			t.Fatalf("dry-run created %s", path)
		}
	}
}

func contains(values []string, want string) bool {
	return containsString(values, want)
}

// A host with thousands of user files must not print thousands of rows: the report lists what
// changes and counts what does not, whether it plans or writes.
func TestReportListsChangesAndCountsTheRest(t *testing.T) {
	host := HostReport{
		Host:   Host{Name: "claude", ConfigDir: "/cfg"},
		Counts: map[ActionClass]int{ActionUpdate: 1, ActionOK: 2, ActionForeign: 3},
		Actions: []Action{
			{Class: ActionOK, Path: "/cfg/skills/a/SKILL.md", Reason: "matches"},
			{Class: ActionOK, Path: "/cfg/skills/b/SKILL.md", Reason: "matches"},
			{Class: ActionUpdate, Path: "/cfg/skills/c/SKILL.md", Reason: "differs"},
			{Class: ActionForeign, Path: "/cfg/skills/mine/x.md", Reason: "user file"},
			{Class: ActionForeign, Path: "/cfg/skills/mine/y.md", Reason: "user file"},
			{Class: ActionForeign, Path: "/cfg/skills/mine/z.md", Reason: "user file"},
		},
		Unchanged: []string{"a", "b"},
		Written:   []string{"c"},
		Foreign:   []string{"/cfg/skills/mine/x.md", "/cfg/skills/mine/y.md", "/cfg/skills/mine/z.md"},
	}
	for _, dryRun := range []bool{true, false} {
		out := Report{DryRun: dryRun, Hosts: []HostReport{host}}.String()
		for _, hidden := range []string{"/cfg/skills/a/SKILL.md", "/cfg/skills/mine/"} {
			if strings.Contains(out, hidden) {
				t.Errorf("dry-run=%v report lists %s row by row:\n%s", dryRun, hidden, out)
			}
		}
		if !strings.Contains(out, "skip-user: 3 files not managed by tsp (left untouched)") {
			t.Errorf("dry-run=%v report does not count the user files:\n%s", dryRun, out)
		}
	}
	if out := (Report{DryRun: true, Hosts: []HostReport{host}}).String(); !strings.Contains(out, "[update] /cfg/skills/c/SKILL.md: differs") {
		t.Errorf("dry-run report hides the update:\n%s", out)
	}
	out := Report{Hosts: []HostReport{host}}.String()
	if !strings.Contains(out, "c ") || !strings.Contains(out, "written") || !strings.Contains(out, "2 skills unchanged") {
		t.Errorf("write report does not list the written skill and count the unchanged ones:\n%s", out)
	}
}

// An explicitly supplied pi host receives the extension plus the skills in Pi's own skill root, where
// a normal `haz el TSP` discovers them. It gets no hook settings and no skill in the extension root.
func TestSyncPiHostInstallsTheExtensionAndDiscoverableSkills(t *testing.T) {
	t.Setenv("TPP_HOME", t.TempDir())
	home := t.TempDir()
	host := PiHost(home)
	report, err := SyncHosts([]Host{host}, bin, Options{})
	if err != nil {
		t.Fatal(err)
	}

	entry := filepath.Join(host.SkillsDir, "tpp", "index.ts")
	got, err := os.ReadFile(entry)
	if err != nil {
		t.Fatalf("pi extension not installed: %v", err)
	}
	want, err := fs.ReadFile(root.Root, "hosts/pi/tsp.ts")
	if err != nil {
		t.Fatalf("embedded hosts/pi/tsp.ts: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("installed extension is %d bytes, want the embedded tsp.ts (%d bytes)", len(got), len(want))
	}

	skillRoot := filepath.Join(home, ".pi", "agent", "skills")
	for _, name := range assets.SkillNames() {
		if _, err := os.Stat(filepath.Join(skillRoot, name, "SKILL.md")); err != nil {
			t.Errorf("pi skill %s not installed where Pi discovers it: %v", name, err)
		}
	}
	var unwanted []string
	if err := filepath.WalkDir(home, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		misplacedSkill := d.Name() == "SKILL.md" && !strings.HasPrefix(path, skillRoot+string(filepath.Separator))
		if !d.IsDir() && (misplacedSkill || d.Name() == "settings.json" || d.Name() == "settings.stop-hook.json") {
			unwanted = append(unwanted, path)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(unwanted) != 0 {
		t.Fatalf("pi host received files outside the paths it loads: %v", unwanted)
	}

	gotReport := hostReport(t, report, "pi")
	if !contains(gotReport.Written, "tpp") {
		t.Fatalf("pi report wrote %v, want the extension component", gotReport.Written)
	}
	if gotReport.SettingsRead || gotReport.SettingsChanged || len(gotReport.RemovedHooks) != 0 {
		t.Fatalf("pi host must not touch hook settings, got %+v", gotReport)
	}

	installationState, err := state.Load()
	if err != nil {
		t.Fatal(err)
	}
	hostState := installationState.Hosts["pi"]
	record, recorded := hostState.Assets[entry]
	digest := sha256.Sum256(want)
	if !recorded || record.SHA256 != hex.EncodeToString(digest[:]) {
		t.Fatalf("state record for the extension = %+v, want sha256:%s", record, hex.EncodeToString(digest[:]))
	}
	if !contains(hostState.Components, "tpp") || !contains(hostState.Components, "test-strategy") {
		t.Fatalf("state components for pi = %v, want the extension and the skills", hostState.Components)
	}
}

// The shared engine's guarantees come from the same code path: dry-run writes nothing, a second
// run is a no-op, and a user-edited extension is refused until --force snapshots it.
func TestSyncPiHostDryRunIdempotenceAndBackup(t *testing.T) {
	stateRoot := t.TempDir()
	t.Setenv("TPP_HOME", stateRoot)
	home := t.TempDir()
	host := PiHost(home)
	entry := filepath.Join(host.SkillsDir, "tpp", "index.ts")
	skillFiles := 0
	if err := fs.WalkDir(assets.Skills(), ".", func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			skillFiles++
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}

	dry, err := SyncHosts([]Host{host}, bin, Options{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if !errors.Is(mustStat(t, entry), os.ErrNotExist) {
		t.Fatal("dry-run wrote the pi extension")
	}
	if got := hostReport(t, dry, "pi").Counts[ActionCreate]; got != len(piExtensionFiles(t, host))+skillFiles {
		t.Fatalf("dry-run planned %d creates, want the extension's %d files and %d skill files", got, len(piExtensionFiles(t, host)), skillFiles)
	}

	if _, err := SyncHosts([]Host{host}, bin, Options{}); err != nil {
		t.Fatal(err)
	}
	second, err := SyncHosts([]Host{host}, bin, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := hostReport(t, second, "pi"); len(got.Written) != 0 || !contains(got.Unchanged, "tpp") {
		t.Fatalf("second run wrote %v, unchanged %v", got.Written, got.Unchanged)
	}

	user := []byte("user edit\n")
	if err := os.WriteFile(entry, user, 0o644); err != nil {
		t.Fatal(err)
	}
	refused, err := SyncHosts([]Host{host}, bin, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(entry); !bytes.Equal(got, user) {
		t.Fatal("sync without --force replaced the user edit")
	}
	if got := hostReport(t, refused, "pi"); !contains(got.Modified, entry) {
		t.Fatalf("modified extension not reported: %+v", got.Modified)
	}
	if dirs := backupDirs(t, stateRoot); len(dirs) != 0 {
		t.Fatalf("refusal created backups: %v", dirs)
	}

	forced, err := SyncHosts([]Host{host}, bin, Options{Force: true})
	if err != nil {
		t.Fatal(err)
	}
	want, err := fs.ReadFile(root.Root, "hosts/pi/tsp.ts")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(entry); !bytes.Equal(got, want) {
		t.Fatal("--force did not restore the embedded extension bytes")
	}
	if hostReport(t, forced, "pi").BackedUp["tpp"] == "" {
		t.Fatal("--force did not report a central backup for the extension")
	}
}

func mustStat(t *testing.T, path string) error {
	t.Helper()
	_, err := os.Stat(path)
	return err
}

func embeddedHostFile(t *testing.T, source string) []byte {
	t.Helper()
	fsys, rel, err := assets.Tree(source)
	if err != nil {
		t.Fatal(err)
	}
	data, err := fs.ReadFile(fsys, rel)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func piExtensionPaths(host Host) (entry, module string) {
	return filepath.Join(host.SkillsDir, "tpp", "index.ts"), filepath.Join(host.SkillsDir, "tpp", "tsp", "memory.ts")
}

// piExtensionFiles maps each installed path to its embedded source, listed from the tree itself.
func piExtensionFiles(t *testing.T, host Host) map[string]string {
	t.Helper()
	modules, err := fs.Glob(assets.Hosts(), "pi/tsp/*.ts")
	if err != nil {
		t.Fatal(err)
	}
	entry, _ := piExtensionPaths(host)
	files := map[string]string{entry: "hosts/pi/tsp.ts"}
	for _, module := range modules {
		rel := filepath.FromSlash(strings.TrimPrefix(module, "pi/"))
		files[filepath.Join(host.SkillsDir, "tpp", rel)] = "hosts/" + module
	}
	return files
}

// A fresh pi sync installs every extension file, never the tests or live harness, and uninstall removes every
// managed file and the tpp directory it owns, while extensions, agent and .pi above it stay.
func TestSyncPiInstallsEveryExtensionFileAndUninstallRemovesCreatedDirs(t *testing.T) {
	t.Setenv("TPP_HOME", t.TempDir())
	home := t.TempDir()
	host := PiHost(home)
	for _, dir := range []string{filepath.Join(home, ".pi", "agent", "extensions")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := SyncHosts([]Host{host}, bin, Options{}); err != nil {
		t.Fatal(err)
	}
	entry, module := piExtensionPaths(host)
	for path, source := range piExtensionFiles(t, host) {
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("pi extension file not installed at %s: %v", path, err)
		}
		if want := embeddedHostFile(t, source); !bytes.Equal(got, want) {
			t.Fatalf("%s is %d bytes, want embedded %s (%d bytes)", path, len(got), source, len(want))
		}
	}
	for _, unwanted := range []string{
		filepath.Join(host.SkillsDir, "tpp", "tsp.test.mjs"),
		filepath.Join(host.SkillsDir, "tpp", "live"),
	} {
		if _, err := os.Stat(unwanted); !os.IsNotExist(err) {
			t.Fatalf("tests or live files must never be installed at %s: %v", unwanted, err)
		}
	}

	report, err := Uninstall(UninstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for path := range piExtensionFiles(t, host) {
		if !contains(report.Removed, path) {
			t.Fatalf("uninstall did not remove %s: %v", path, report.Removed)
		}
	}
	for path := range piExtensionFiles(t, host) {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("uninstall left %s: %v", path, err)
		}
	}
	for _, gone := range []string{
		entry,
		module,
		filepath.Join(host.SkillsDir, "tpp", "tsp"),
		filepath.Join(host.SkillsDir, "tpp"),
	} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("uninstall left tpp path %s: %v", gone, err)
		}
	}
	for _, kept := range []string{
		host.SkillsDir,
		filepath.Join(home, ".pi", "agent"),
		filepath.Join(home, ".pi"),
	} {
		if info, err := os.Stat(kept); err != nil || !info.IsDir() {
			t.Errorf("uninstall removed existing directory %s: %v", kept, err)
		}
	}
	if _, err := os.Stat(home); err != nil {
		t.Fatalf("uninstall removed the home directory: %v", err)
	}
}

// Skills keep their directories exactly as 1.1.7 left them, for Pi and for another host.
func TestUninstallLeavesSkillDirectoriesForPiAndOtherHosts(t *testing.T) {
	t.Setenv("TPP_HOME", t.TempDir())
	home := t.TempDir()
	pi := PiHost(home)
	claude := Host{Name: "claude", ConfigDir: filepath.Join(home, ".claude"), SkillsDir: filepath.Join(home, ".claude", "skills")}
	if _, err := SyncHosts([]Host{pi, claude}, bin, Options{}); err != nil {
		t.Fatal(err)
	}
	if _, err := Uninstall(UninstallOptions{}); err != nil {
		t.Fatal(err)
	}
	skill := assets.SkillNames()[0]
	for _, dir := range []string{
		filepath.Join(pi.SkillRoot, skill),
		pi.SkillRoot,
		filepath.Join(claude.SkillsDir, skill),
		claude.SkillsDir,
	} {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			t.Errorf("uninstall removed skill directory %s: %v", dir, err)
		}
	}
}

// Uninstall removes only empty directories inside tpp: a user file inside tpp/tsp survives with its directories.
func TestUninstallPiKeepsUserFilesInExtensionDirs(t *testing.T) {
	t.Setenv("TPP_HOME", t.TempDir())
	home := t.TempDir()
	host := PiHost(home)
	if _, err := SyncHosts([]Host{host}, bin, Options{}); err != nil {
		t.Fatal(err)
	}
	entry, module := piExtensionPaths(host)
	userFile := filepath.Join(host.SkillsDir, "tpp", "tsp", "notes.txt")
	if err := os.WriteFile(userFile, []byte("my notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Uninstall(UninstallOptions{}); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(userFile); err != nil || string(data) != "my notes\n" {
		t.Fatalf("uninstall touched the user's file %s: %q, %v", userFile, data, err)
	}
	for _, gone := range []string{entry, module} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Errorf("uninstall left managed file %s: %v", gone, err)
		}
	}
	for _, kept := range []string{filepath.Join(host.SkillsDir, "tpp", "tsp"), filepath.Join(host.SkillsDir, "tpp")} {
		if info, err := os.Stat(kept); err != nil || !info.IsDir() {
			t.Errorf("uninstall removed directory holding the user file %s: %v", kept, err)
		}
	}
}

// A symlinked tpp directory is never followed or removed, and nothing inside its target is touched.
func TestUninstallPiLeavesSymlinkedTpp(t *testing.T) {
	t.Setenv("TPP_HOME", t.TempDir())
	home := t.TempDir()
	host := PiHost(home)
	if _, err := SyncHosts([]Host{host}, bin, Options{}); err != nil {
		t.Fatal(err)
	}
	tpp := filepath.Join(host.SkillsDir, "tpp")
	target := filepath.Join(home, "user-target")
	if err := os.MkdirAll(filepath.Join(target, "tsp"), 0o755); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(target, "keep.txt")
	if err := os.WriteFile(sentinel, []byte("user\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(tpp); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, tpp); err != nil {
		t.Fatal(err)
	}
	if _, err := Uninstall(UninstallOptions{}); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(tpp)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("uninstall removed or replaced the symlink %s: %v, %v", tpp, info, err)
	}
	if info, err := os.Stat(filepath.Join(target, "tsp")); err != nil || !info.IsDir() {
		t.Errorf("uninstall followed the symlink and removed its target directory: %v", err)
	}
	if data, err := os.ReadFile(sentinel); err != nil || string(data) != "user\n" {
		t.Errorf("uninstall touched the symlink target's file %s: %q, %v", sentinel, data, err)
	}
}

// Upgrading an installation that has only index.ts (as 1.1.7 left it) works without --force and installs the
// module beside the updated entry.
func TestSyncPiUpgradesAnIndexOnlyInstallWithoutForce(t *testing.T) {
	t.Setenv("TPP_HOME", t.TempDir())
	home := t.TempDir()
	host := PiHost(home)
	entry, module := piExtensionPaths(host)
	old := []byte("// 1.1.7 entry\nexport default function () {}\n")
	if err := os.MkdirAll(filepath.Dir(entry), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entry, old, 0o644); err != nil {
		t.Fatal(err)
	}
	st := &state.State{SchemaVersion: 1, Hosts: map[string]state.HostState{"pi": {
		ConfigDir:  host.ConfigDir,
		Components: []string{"tpp"},
		Assets: map[string]state.AssetRecord{entry: {
			SHA256: digestBytes(old), Mode: 0o644, FromVersion: "1.1.7",
		}},
	}}}
	if _, err := st.Save(); err != nil {
		t.Fatal(err)
	}

	report, err := SyncHosts([]Host{host}, bin, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := hostReport(t, report, "pi"); contains(got.Modified, entry) || contains(got.Modified, module) {
		t.Fatalf("upgrade refused or skipped files without --force: modified=%v", got.Modified)
	}
	for path, source := range piExtensionFiles(t, host) {
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("upgrade did not install %s: %v", path, err)
		}
		if want := embeddedHostFile(t, source); !bytes.Equal(got, want) {
			t.Fatalf("%s differs from embedded %s after upgrade", path, source)
		}
	}
	if err := filepath.WalkDir(filepath.Join(host.SkillsDir, "tpp"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if _, shipped := piExtensionFiles(t, host)[path]; !shipped {
			t.Errorf("normal upgrade left unexpected or temporary file %s", path)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	after, err := state.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{entry, module} {
		if _, recorded := after.Hosts["pi"].Assets[path]; !recorded {
			t.Errorf("upgrade did not record %s in state", path)
		}
	}
}

// A failed upgrade must not leave the new index.ts beside a missing module: a staging failure restores nothing
// because nothing was renamed, removes temporaries, leaves state untouched, and a later sync succeeds without --force.
func TestSyncPiRollsBackWhenModuleDirUnwritable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes in unwritable directories")
	}
	t.Setenv("TPP_HOME", t.TempDir())
	home := t.TempDir()
	host := PiHost(home)
	entry, module := piExtensionPaths(host)
	old := []byte("// 1.1.7 entry\nexport default function () {}\n")
	if err := os.MkdirAll(filepath.Dir(entry), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entry, old, 0o644); err != nil {
		t.Fatal(err)
	}
	st := &state.State{SchemaVersion: 1, Hosts: map[string]state.HostState{"pi": {
		ConfigDir:  host.ConfigDir,
		Components: []string{"tpp"},
		Assets: map[string]state.AssetRecord{entry: {
			SHA256: digestBytes(old), Mode: 0o644, FromVersion: "1.1.7",
		}},
	}}}
	if _, err := st.Save(); err != nil {
		t.Fatal(err)
	}
	statePath, err := state.Path()
	if err != nil {
		t.Fatal(err)
	}
	stateBefore, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	tspDir := filepath.Dir(module)
	if err := os.MkdirAll(tspDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(tspDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(tspDir, 0o755) })

	if _, err := SyncHosts([]Host{host}, bin, Options{}); err == nil {
		t.Fatalf("sync succeeded with unwritable module directory %s", tspDir)
	}
	if got, err := os.ReadFile(entry); err != nil || !bytes.Equal(got, old) {
		t.Fatalf("failed sync changed index.ts: %q, %v", got, err)
	}
	if _, err := os.Stat(module); !os.IsNotExist(err) {
		t.Fatalf("failed sync left the new module %s: %v", module, err)
	}
	entries, err := os.ReadDir(filepath.Join(host.SkillsDir, "tpp"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != "index.ts" && entry.Name() != "tsp" {
			t.Errorf("failed sync left temporary or new file %s", filepath.Join(host.SkillsDir, "tpp", entry.Name()))
		}
	}
	if entries, err := os.ReadDir(tspDir); err != nil || len(entries) != 0 {
		t.Fatalf("failed sync left files in %s: %v, %v", tspDir, entries, err)
	}
	stateAfter, err := os.ReadFile(statePath)
	if err != nil || !bytes.Equal(stateBefore, stateAfter) {
		t.Fatalf("failed sync changed state.json: %v", err)
	}

	if err := os.Chmod(tspDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := SyncHosts([]Host{host}, bin, Options{}); err != nil {
		t.Fatalf("sync after restoring permissions failed without --force: %v", err)
	}
	for path, source := range piExtensionFiles(t, host) {
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, embeddedHostFile(t, source)) {
			t.Fatalf("sync after restoring permissions did not install %s: %v", path, err)
		}
	}
}

// The same protection holds when the extension directory itself is unwritable.
func TestSyncPiRollsBackWhenExtensionDirUnwritable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes in unwritable directories")
	}
	t.Setenv("TPP_HOME", t.TempDir())
	home := t.TempDir()
	host := PiHost(home)
	entry, module := piExtensionPaths(host)
	old := []byte("// 1.1.7 entry\nexport default function () {}\n")
	tppDir := filepath.Dir(entry)
	if err := os.MkdirAll(tppDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(entry, old, 0o644); err != nil {
		t.Fatal(err)
	}
	st := &state.State{SchemaVersion: 1, Hosts: map[string]state.HostState{"pi": {
		ConfigDir:  host.ConfigDir,
		Components: []string{"tpp"},
		Assets:     map[string]state.AssetRecord{entry: {SHA256: digestBytes(old), Mode: 0o644, FromVersion: "1.1.7"}},
	}}}
	if _, err := st.Save(); err != nil {
		t.Fatal(err)
	}
	statePath, err := state.Path()
	if err != nil {
		t.Fatal(err)
	}
	stateBefore, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(tppDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(tppDir, 0o755) })

	if _, err := SyncHosts([]Host{host}, bin, Options{}); err == nil {
		t.Fatalf("sync succeeded with unwritable extension directory %s", tppDir)
	}
	if got, err := os.ReadFile(entry); err != nil || !bytes.Equal(got, old) {
		t.Fatalf("failed sync changed index.ts: %q, %v", got, err)
	}
	if _, err := os.Stat(module); !os.IsNotExist(err) {
		t.Fatalf("failed sync left the new module %s: %v", module, err)
	}
	if _, err := os.Stat(filepath.Dir(module)); !os.IsNotExist(err) {
		t.Fatalf("failed sync created the module directory: %v", err)
	}
	entries, err := os.ReadDir(tppDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() != "index.ts" {
			t.Errorf("failed sync left temporary or new file %s", filepath.Join(tppDir, entry.Name()))
		}
	}
	stateAfter, err := os.ReadFile(statePath)
	if err != nil || !bytes.Equal(stateBefore, stateAfter) {
		t.Fatalf("failed sync changed state.json: %v", err)
	}

	if err := os.Chmod(tppDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := SyncHosts([]Host{host}, bin, Options{}); err != nil {
		t.Fatalf("sync after restoring permissions failed without --force: %v", err)
	}
	for path, source := range piExtensionFiles(t, host) {
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, embeddedHostFile(t, source)) {
			t.Fatalf("sync after restoring permissions did not install %s: %v", path, err)
		}
	}
}

// A user-edited module is not overwritten without --force, and the rest of the extension is left on its old
// version instead of becoming a mixed, potentially unloadable set; --force restores the whole set.
func TestSyncPiKeepsExtensionCoherentWhenAModuleIsModified(t *testing.T) {
	t.Setenv("TPP_HOME", t.TempDir())
	home := t.TempDir()
	host := PiHost(home)
	entry, module := piExtensionPaths(host)
	oldEntry := []byte("// previous entry\nexport default function () {}\n")
	oldModule := []byte("// previous module\nexport const previous = true;\n")
	for path, body := range map[string][]byte{entry: oldEntry, module: oldModule} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	st := &state.State{SchemaVersion: 1, Hosts: map[string]state.HostState{"pi": {
		ConfigDir:  host.ConfigDir,
		Components: []string{"tpp"},
		Assets: map[string]state.AssetRecord{
			entry:  {SHA256: digestBytes(oldEntry), Mode: 0o644, FromVersion: "1.1.7"},
			module: {SHA256: digestBytes(oldModule), Mode: 0o644, FromVersion: "1.1.7"},
		},
	}}}
	if _, err := st.Save(); err != nil {
		t.Fatal(err)
	}
	userEdit := []byte("// user edited module\nexport const custom = true;\n")
	if err := os.WriteFile(module, userEdit, 0o644); err != nil {
		t.Fatal(err)
	}

	report, err := SyncHosts([]Host{host}, bin, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if got := hostReport(t, report, "pi"); !contains(got.Modified, module) {
		t.Fatalf("modified module %s not reported: modified=%v", module, got.Modified)
	}
	if got, err := os.ReadFile(module); err != nil || !bytes.Equal(got, userEdit) {
		t.Fatalf("sync without --force overwrote the user-edited module: %q, %v", got, err)
	}
	if got, err := os.ReadFile(entry); err != nil || !bytes.Equal(got, oldEntry) {
		t.Fatalf("sync updated the entry while skipping a modified module, leaving a mixed version: %q, %v", got, err)
	}
	after, err := state.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := after.Hosts["pi"].Assets[entry].SHA256; got != digestBytes(oldEntry) {
		t.Fatalf("state recorded the entry as updated while the extension was skipped: %s", got)
	}

	if _, err := SyncHosts([]Host{host}, bin, Options{Force: true}); err != nil {
		t.Fatal(err)
	}
	for path, source := range piExtensionFiles(t, host) {
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("--force did not write %s: %v", path, err)
		}
		if want := embeddedHostFile(t, source); !bytes.Equal(got, want) {
			t.Fatalf("--force did not restore %s from embedded %s", path, source)
		}
	}
}

// The installed copy is not merely the right bytes: node can import index.ts from the temporary home and resolve
// its module import, the same way the tests import ./tsp.ts.
func TestInstalledPiExtensionLoadsFromTemporaryHome(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH")
	}
	t.Setenv("TPP_HOME", t.TempDir())
	home := t.TempDir()
	host := PiHost(home)
	if _, err := SyncHosts([]Host{host}, bin, Options{}); err != nil {
		t.Fatal(err)
	}
	entry, module := piExtensionPaths(host)
	if _, err := os.Stat(module); err != nil {
		t.Fatalf("module was not installed beside the entry: %v", err)
	}
	script := filepath.Join(t.TempDir(), "load-installed.mjs")
	body := `import { registerHooks } from "node:module";
import { pathToFileURL } from "node:url";
const stub = "data:text/javascript," + encodeURIComponent("export const truncateToWidth = (text) => text; export const visibleWidth = () => 0;");
registerHooks({
  resolve(specifier, context, nextResolve) {
    if (specifier === "@earendil-works/pi-tui") return { url: stub, shortCircuit: true, format: "module" };
    return nextResolve(specifier, context);
  },
});
const mod = await import(pathToFileURL(process.argv[2]).href);
if (typeof mod.default !== "function") throw new Error("installed extension has no default export");
if (typeof mod.createMemoryWatcher !== "function") throw new Error("installed extension did not load its memory module");
`
	if err := os.WriteFile(script, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, script, entry).CombinedOutput(); err != nil {
		t.Fatalf("node could not load the installed extension %s: %v\n%s", entry, err, out)
	}
}

// The Gemini CLI fires AfterAgent where Claude Code fires Stop, and the payload shape is the same, so the
// gate is wired onto the event that host actually runs instead of the one Claude named.
func TestGeminiGetsTheGateOnAfterAgent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if _, _, err := persistWiredHook(path, map[string]any{}, nil, "tsp gate", HookEventGemini, false); err != nil {
		t.Fatalf("wiring: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var settings map[string]any
	if json.Unmarshal(raw, &settings) != nil {
		t.Fatalf("settings are not JSON: %s", raw)
	}
	hooks, _ := settings["hooks"].(map[string]any)
	if _, ok := hooks[HookEventGemini]; !ok {
		t.Fatalf("settings = %s, want the gate on %s", raw, HookEventGemini)
	}
	if _, ok := hooks["Stop"]; ok {
		t.Fatalf("settings = %s, want no Stop hook on a host that never fires one", raw)
	}
}
