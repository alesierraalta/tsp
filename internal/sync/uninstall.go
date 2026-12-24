package sync

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/alesierraalta/tsp/internal/assets"
	"github.com/alesierraalta/tsp/internal/manifest"
	"github.com/alesierraalta/tsp/internal/state"
)

// UninstallClass names what uninstall would do with one recorded path or the wired hook.
type UninstallClass string

const (
	UninstallRemove   UninstallClass = "remove"   // ours to delete: managed intact, forced modified, or orphan under Orphans
	UninstallModified UninstallClass = "modified" // disk differs from the state record; refuses without Force
	UninstallOrphan   UninstallClass = "orphan"   // recorded but no longer shipped; kept unless Orphans
	UninstallForeign  UninstallClass = "foreign"  // a same-named skill another tool owns; never touched
	UninstallHook     UninstallClass = "hook"     // the Stop gate state records as wired
)

// UninstallOptions controls one uninstall run.
type UninstallOptions struct {
	DryRun  bool
	Orphans bool // also remove recorded paths the manifest no longer ships
	Force   bool // snapshot modified content to the central backup store, then remove it
	// ConfigDir, when non-empty, is the explicit Claude config directory for the hook; the
	// recorded host directory wins when the operator does not name one.
	ConfigDir string
	// Home is where to look for an unrecorded Pi extension when ConfigDir names none; empty never
	// looks at the real home.
	Home string
}

// UninstallAction is one planned step; building the plan writes nothing.
type UninstallAction struct {
	Class  UninstallClass
	Host   string
	Path   string // settings.json for the hook, the recorded asset path otherwise
	Reason string
	// Backup marks a removal that must snapshot the file first because the disk copy
	// differs from what state recorded.
	Backup bool
	// pruneDir is the Pi extension's own tpp directory when this removal may prune
	// empty directories inside it. Unexported: cleanup metadata, never part of the report.
	pruneDir string
}

// UninstallReport says what an uninstall did, or would do under DryRun.
type UninstallReport struct {
	DryRun          bool
	Actions         []UninstallAction
	Removed         []string
	BackedUp        map[string]string // asset path -> snapshot directory
	RemovedHooks    []string
	SettingsChanged bool
	StateWritten    bool

	hookDone bool
}

type uninstallPlan struct {
	report       UninstallReport
	blocked      []string
	settings     map[string]any
	settingsPath string
}

// Uninstall removes what this tool recorded as installed: the managed assets in state and the
// Stop gate it wired. A plain run removes the assets whose disk content still matches the state
// record and unwires the hook; paths the manifest no longer ships (the orphan class) are only
// removed with Orphans, and modified content only with Force, which snapshots it to the central
// backup store first exactly as sync --force does. DryRun writes nothing. Applying drops each
// host's records as its assets go and keeps Features, so a reinstall inherits the operator's
// opt-ins. Foreign paths are never recorded as ours, so they are never touched.
func Uninstall(opts UninstallOptions) (UninstallReport, error) {
	report := UninstallReport{DryRun: opts.DryRun, BackedUp: map[string]string{}}
	installationState, err := state.Load()
	if err != nil {
		return report, err
	}
	components := manifest.Components()
	files, err := manifest.Files()
	if err != nil {
		return report, err
	}
	plan, err := planUninstall(installationState, components, files, opts)
	if err != nil {
		return plan.report, err
	}
	if len(plan.blocked) > 0 {
		return plan.report, fmt.Errorf("%d recorded file(s) were modified after install; pass --force to back them up and remove them: %s",
			len(plan.blocked), strings.Join(plan.blocked, ", "))
	}
	if opts.DryRun {
		return plan.report, nil
	}
	stateDirty, err := applyUninstall(&plan, installationState)
	if err != nil {
		return plan.report, err
	}
	if stateDirty {
		installationState.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		plan.report.StateWritten, err = installationState.Save()
		if err != nil {
			return plan.report, err
		}
	}
	return plan.report, nil
}

// planUninstall classifies every asset state recorded for every host, in a deterministic order
// (hosts by name, assets by path, then the hook), and reads settings.json when a gate is wired so
// apply never discovers a refusal or an unreadable file after it already deleted something.
func planUninstall(st *state.State, components []manifest.Component, files map[string][]manifest.File, opts UninstallOptions) (uninstallPlan, error) {
	plan := uninstallPlan{report: UninstallReport{DryRun: opts.DryRun, BackedUp: map[string]string{}}}
	hosts := make([]string, 0, len(st.Hosts))
	for name := range st.Hosts {
		hosts = append(hosts, name)
	}
	sort.Strings(hosts)
	for _, name := range hosts {
		hostState := st.Hosts[name]
		host := hostForConfig(name, hostState.ConfigDir)
		claims, _ := manifestClaims(host, components, files)
		// A same-named skill another tool owns is not tsp's to delete, even when state still
		// records files on its paths.
		foreignSkills := foreignSkillDirs(host)
		skillsDir := host.componentDir(manifest.KindSkill)
		paths := make([]string, 0, len(hostState.Assets))
		for path := range hostState.Assets {
			paths = append(paths, path)
		}
		sort.Strings(paths)
		for _, path := range paths {
			action, blocked, err := classifyUninstallAsset(path, hostState.Assets[path], claims, skillsDir, foreignSkills, opts)
			if err != nil {
				return plan, err
			}
			if blocked {
				plan.blocked = append(plan.blocked, path)
			}
			action.Host = name
			if action.Class == UninstallRemove {
				action.pruneDir = piExtensionPruneDir(host, path)
			}
			plan.report.Actions = append(plan.report.Actions, action)
		}
		if hostState.Hook != nil && hostState.Hook.Wired {
			action, err := planUninstallHook(name, hostState, opts, &plan)
			if err != nil {
				return plan, err
			}
			plan.report.Actions = append(plan.report.Actions, action)
		}
	}
	home := homeOf(opts.ConfigDir)
	if home == "" {
		home = opts.Home
	}
	if home != "" {
		if _, recorded := st.Hosts["pi"]; !recorded {
			actions, blocked, err := classifyUnrecordedExtension(home, opts)
			if err != nil {
				return plan, err
			}
			if len(actions) > 0 {
				plan.blocked = append(plan.blocked, blocked...)
				plan.report.Actions = append(plan.report.Actions, actions...)
			}
		}
	}
	plan.report.Actions = append(plan.report.Actions, planGitWrapperActions()...)
	return plan, nil
}

const gitWrapperMarker = "# tsp-git-wrapper-v1"

func planGitWrapperActions() []UninstallAction {
	root, err := state.Root()
	if err != nil {
		return nil
	}
	wrapperRoot := filepath.Join(root, "git-wrapper")
	entries, err := os.ReadDir(wrapperRoot)
	if err != nil {
		return nil
	}
	var actions []UninstallAction
	addOwned := func(dir string) {
		items, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, it := range items {
			if it.IsDir() {
				continue
			}
			p := filepath.Join(dir, it.Name())
			switch {
			case it.Name() == "git":
				data, err := os.ReadFile(p)
				if err == nil && strings.Contains(string(data[:min(len(data), 64)]), gitWrapperMarker) {
					actions = append(actions, UninstallAction{
						Class:  UninstallRemove,
						Host:   "pi",
						Path:   p,
						Reason: "tsp publish-guard git wrapper",
					})
				}
			case it.Name() == ".warned-missing-tsp" || it.Name() == ".warned-old-tsp" || strings.HasPrefix(it.Name(), ".git.tmp."):
				actions = append(actions, UninstallAction{
					Class:  UninstallRemove,
					Host:   "pi",
					Path:   p,
					Reason: "tsp publish-guard wrapper state",
				})
			}
		}
	}
	addOwned(wrapperRoot)
	for _, e := range entries {
		if e.IsDir() && len(e.Name()) == 12 && isHexLower(e.Name()) {
			addOwned(filepath.Join(wrapperRoot, e.Name()))
		}
	}
	return actions
}

func isHexLower(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func removeEmptyWrapperDirs(removed []string) {
	root, err := state.Root()
	if err != nil {
		return
	}
	wrapperRoot := filepath.Join(root, "git-wrapper")
	seen := map[string]bool{}
	for _, p := range removed {
		d := filepath.Dir(p)
		if seen[d] {
			continue
		}
		seen[d] = true
		if d != wrapperRoot && filepath.Dir(d) == wrapperRoot && len(filepath.Base(d)) == 12 && isHexLower(filepath.Base(d)) {
			_ = os.Remove(d)
		}
	}
	_ = os.Remove(wrapperRoot)
}

// homeOf is the home directory a config dir lives under, which is where the opt-in Pi host
// keeps its extension; an unnamed config dir names no home.
func homeOf(configDir string) string {
	if configDir == "" {
		return ""
	}
	return filepath.Dir(configDir)
}

// classifyUnrecordedExtension handles a Pi extension state never recorded, as an install from
// before state tracking leaves: each shipped file present is TSP's when it matches its shipped
// copy, and it refuses without --force when it differs, exactly as a recorded modified asset does.
func classifyUnrecordedExtension(home string, opts UninstallOptions) ([]UninstallAction, []string, error) {
	files, err := manifest.ComponentFiles("tpp")
	if err != nil {
		return nil, nil, err
	}
	dir := filepath.Join(home, ".pi", "agent", "extensions", "tpp")
	var actions []UninstallAction
	var blocked []string
	for _, file := range files {
		path := filepath.Join(dir, filepath.FromSlash(file.Rel))
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, nil, fmt.Errorf("read pi extension %s: %w", path, err)
		}
		action := UninstallAction{Class: UninstallRemove, Host: "pi", Path: path, pruneDir: dir}
		if digestBytes(data) == file.SHA256 {
			action.Reason = "no state records this pi extension, but it matches the shipped one; removed as a managed asset"
			actions = append(actions, action)
			continue
		}
		if !opts.Force {
			action.Class = UninstallModified
			action.Reason = "no state records this pi extension and it differs from the shipped one; refusing without --force"
			blocked = append(blocked, path)
			actions = append(actions, action)
			continue
		}
		action.Backup = true
		action.Reason = "no state records this pi extension and it differs from the shipped one; --force snapshots it before removal"
		actions = append(actions, action)
	}
	return actions, blocked, nil
}

// piExtensionPruneDir names the Pi extension's own tpp directory when path is one of its
// files; every other path, including Pi skills and any other host, never prunes.
func piExtensionPruneDir(host Host, path string) string {
	if host.Name != "pi" {
		return ""
	}
	dir := filepath.Join(host.SkillsDir, "tpp")
	rel, err := filepath.Rel(dir, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	return dir
}

// realDirChain reports whether every directory from extensionDir through dir is a real
// directory, never a symlink: pruning may remove tpp and empty directories inside it, and
// must leave a symlinked tpp or child untouched instead of following it.
func realDirChain(extensionDir, dir string) bool {
	info, err := os.Lstat(extensionDir)
	if err != nil || !info.IsDir() {
		return false
	}
	rel, err := filepath.Rel(extensionDir, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	if rel == "." {
		return true
	}
	current := extensionDir
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err != nil || !info.IsDir() {
			return false
		}
	}
	return true
}

// pruneEmptyExtensionDirs removes now-empty directories from dir up to and including the Pi
// extension's tpp directory, never its parent extensions directory. Anything else in a
// directory, or a symlink anywhere in the chain, stops the walk.
func pruneEmptyExtensionDirs(dir, extensionDir string) {
	if extensionDir == "" || !realDirChain(extensionDir, dir) {
		return
	}
	stop := filepath.Dir(extensionDir)
	for dir != stop {
		if err := os.Remove(dir); err != nil {
			return
		}
		dir = filepath.Dir(dir)
	}
}

// foreignSkillDirs names the skill directories under a host's skill root whose SKILL.md carries an
// author this build does not ship. The whole directory is another tool's, including any paths state
// still records from an earlier tsp install.
func foreignSkillDirs(host Host) map[string]string {
	root := host.componentDir(manifest.KindSkill)
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	foreign := map[string]string{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(root, entry.Name(), "SKILL.md"))
		if err != nil {
			continue
		}
		if author := assets.FrontmatterAuthor(data); assets.ForeignAuthor(author) {
			foreign[entry.Name()] = author
		}
	}
	return foreign
}

// foreignSkillOf answers which foreign skill directory holds path, if any.
func foreignSkillOf(skillsDir string, foreignSkills map[string]string, path string) (string, string, bool) {
	for name, author := range foreignSkills {
		dir := filepath.Join(skillsDir, name)
		rel, err := filepath.Rel(dir, path)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return name, author, true
		}
	}
	return "", "", false
}

// classifyUninstallAsset decides one recorded path: managed content that still matches state is
// removed; modified content refuses without Force; orphans (no longer shipped) are removed only
// when Orphans asked for them. It reports whether the refusal blocks the whole run. A path inside
// a skill directory another tool owns is never removed, with or without Force or Orphans.
func classifyUninstallAsset(path string, record state.AssetRecord, claims map[string]assetClaim, skillsDir string, foreignSkills map[string]string, opts UninstallOptions) (UninstallAction, bool, error) {
	if name, author, foreign := foreignSkillOf(skillsDir, foreignSkills, path); foreign {
		return UninstallAction{
			Class:  UninstallForeign,
			Path:   path,
			Reason: fmt.Sprintf("%s: another tool's skill (author %s), left alone", name, author),
		}, false, nil
	}
	data, err := os.ReadFile(path)
	absent := errors.Is(err, os.ErrNotExist)
	if err != nil && !absent {
		return UninstallAction{}, false, fmt.Errorf("read recorded asset %s: %w", path, err)
	}
	digest := ""
	if !absent {
		digest = digestBytes(data)
	}
	modified := digest != "" && digest != record.SHA256
	_, claimed := claims[path]
	action := UninstallAction{Path: path}

	switch {
	case !claimed && !opts.Orphans:
		action.Class = UninstallOrphan
		action.Reason = "state records this path, but the manifest no longer ships it; kept without --orphans"
		return action, false, nil
	case modified && !opts.Force:
		action.Class = UninstallModified
		action.Reason = fmt.Sprintf("disk digest %s differs from state record %s; refusing without --force", digest, record.SHA256)
		return action, true, nil
	default:
		action.Class = UninstallRemove
		action.Backup = modified
		switch {
		case absent:
			action.Reason = "recorded path is already absent; the state record will be dropped"
		case modified:
			action.Reason = fmt.Sprintf("disk digest %s differs from state record %s; --force snapshots it to the central backup store before removal", digest, record.SHA256)
		case !claimed:
			action.Reason = "state records this path, but the manifest no longer ships it; removed because --orphans was given"
		default:
			action.Reason = fmt.Sprintf("disk digest %s matches the state record; managed asset", digest)
		}
		return action, false, nil
	}
}

// planUninstallHook reads settings.json and simulates the unwire so DryRun sees the real plan and
// an unreadable settings file stops the run before anything is deleted.
func planUninstallHook(name string, hostState state.HostState, opts UninstallOptions, plan *uninstallPlan) (UninstallAction, error) {
	configDir := hostState.ConfigDir
	if name == "claude" && opts.ConfigDir != "" {
		configDir = opts.ConfigDir
	}
	settingsPath := filepath.Join(configDir, "settings.json")
	settings, _, err := loadSettings(settingsPath)
	if err != nil {
		return UninstallAction{}, err
	}
	changed, removed := unwireHook(settings, HookEventClaude)
	plan.settings = settings
	plan.settingsPath = settingsPath
	plan.report.SettingsChanged = changed
	plan.report.RemovedHooks = removed
	reason := fmt.Sprintf("state records the Stop hook as wired; would remove %s from %s", strings.Join(removed, ", "), settingsPath)
	if len(removed) == 0 {
		reason = fmt.Sprintf("state records the Stop hook as wired, but %s carries no tsp gate entry", settingsPath)
	}
	return UninstallAction{Class: UninstallHook, Host: name, Path: settingsPath, Reason: reason}, nil
}

// applyUninstall executes the plan: snapshot, delete, unwire, then report whether state must be
// saved. It runs only after every refusal has already stopped the run.
func applyUninstall(plan *uninstallPlan, st *state.State) (bool, error) {
	type cleanup struct {
		dropped     map[string]bool
		hookCleared bool
	}
	cleanups := map[string]*cleanup{}
	cleanupFor := func(host string) *cleanup {
		if cleanups[host] == nil {
			cleanups[host] = &cleanup{dropped: map[string]bool{}}
		}
		return cleanups[host]
	}
	var backups *backupStore
	removals := make([]UninstallAction, 0)

	for _, action := range plan.report.Actions {
		switch action.Class {
		case UninstallRemove:
			if action.Backup {
				if backups == nil {
					created, err := newBackupStore()
					if err != nil {
						return false, err
					}
					backups = created
				}
				if err := backups.Snapshot(action.Path); err != nil {
					return false, err
				}
				plan.report.BackedUp[action.Path] = backups.Dir()
			}
			if err := os.Remove(action.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return false, fmt.Errorf("remove %s: %w", action.Path, err)
			}
			plan.report.Removed = append(plan.report.Removed, action.Path)
			removals = append(removals, action)
			cleanupFor(action.Host).dropped[action.Path] = true
		case UninstallHook:
			plan.report.hookDone = true
			if plan.report.SettingsChanged {
				out, err := marshalSettings(plan.settings)
				if err != nil {
					return false, err
				}
				if err := os.MkdirAll(filepath.Dir(plan.settingsPath), 0o755); err != nil {
					return false, err
				}
				if err := os.WriteFile(plan.settingsPath, out, 0o644); err != nil {
					return false, err
				}
			}
			cleanupFor(action.Host).hookCleared = true
		}
	}

	stateDirty := false
	for name, done := range cleanups {
		hostState, recorded := st.Hosts[name]
		if !recorded {
			continue
		}
		for path := range done.dropped {
			if _, ok := hostState.Assets[path]; ok {
				delete(hostState.Assets, path)
				stateDirty = true
			}
		}
		if done.hookCleared && hostState.Hook != nil {
			hostState.Hook = nil
			stateDirty = true
		}
		if len(hostState.Assets) == 0 && hostState.Hook == nil {
			delete(st.Hosts, name)
			stateDirty = true
			continue
		}
		st.Hosts[name] = hostState
	}
	removeEmptyWrapperDirs(plan.report.Removed)
	for _, action := range removals {
		if action.pruneDir != "" {
			pruneEmptyExtensionDirs(filepath.Dir(action.Path), action.pruneDir)
		}
	}
	return stateDirty, nil
}

// String renders the report for a terminal: a dry run and a refusal show the plan, an applied run
// shows the results.
func (r UninstallReport) String() string {
	var b strings.Builder
	prefix := ""
	if r.DryRun {
		prefix = "[dry-run] "
	}
	if len(r.Actions) == 0 {
		return prefix + "nothing to uninstall\n"
	}
	foreignReported := map[string]bool{}
	for _, action := range r.Actions {
		switch action.Class {
		case UninstallModified:
			fmt.Fprintf(&b, "%smodified: %s (refusing without --force)\n", prefix, action.Path)
		case UninstallOrphan:
			fmt.Fprintf(&b, "%sorphan: %s (kept without --orphans)\n", prefix, action.Path)
		case UninstallForeign:
			// One sentence per skill: the action is planned once per recorded path, and the
			// line names the skill rather than the path.
			if foreignReported[action.Reason] {
				continue
			}
			foreignReported[action.Reason] = true
			fmt.Fprintf(&b, "%s%s\n", prefix, action.Reason)
		case UninstallRemove:
			if containsString(r.Removed, action.Path) {
				if dir, ok := r.BackedUp[action.Path]; ok {
					fmt.Fprintf(&b, "%sremoved %s (snapshot at %s)\n", prefix, action.Path, dir)
				} else {
					fmt.Fprintf(&b, "%sremoved %s\n", prefix, action.Path)
				}
			} else {
				fmt.Fprintf(&b, "%s[remove] %s: %s\n", prefix, action.Path, action.Reason)
			}
		case UninstallHook:
			switch {
			case r.DryRun:
				fmt.Fprintf(&b, "%s[hook] %s: %s\n", prefix, action.Path, action.Reason)
			case r.hookDone && r.SettingsChanged:
				fmt.Fprintf(&b, "%sunwired Stop gate from %s (%s)\n", prefix, action.Path, strings.Join(r.RemovedHooks, ", "))
			case r.hookDone:
				fmt.Fprintf(&b, "%sStop gate already absent in %s\n", prefix, action.Path)
			default:
				fmt.Fprintf(&b, "%s[hook] %s: %s\n", prefix, action.Path, action.Reason)
			}
		}
	}
	if r.StateWritten {
		fmt.Fprintf(&b, "%sstate updated (hosts cleared, features kept)\n", prefix)
	}
	return b.String()
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
