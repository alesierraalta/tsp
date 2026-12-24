package sync

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	"github.com/alesierraalta/tsp/internal/assets"
	"github.com/alesierraalta/tsp/internal/manifest"
	"github.com/alesierraalta/tsp/internal/state"
)

type stagedExtensionFile struct {
	action       Action
	payload      manifest.File
	target       string
	temp         string
	original     []byte
	originalMode os.FileMode
	existed      bool
}

// executeExtensionActions commits all changed files of one extension component together: every changed file is
// staged beside its destination first, then backups are taken, then modules are renamed before the entry index.ts.
// A staging failure changes nothing; a rename failure restores already-replaced files and removes newly created ones.
func executeExtensionActions(actions []Action, host Host, opts Options, payloads map[string]manifest.File, installationState *state.State, backups *backupStore, report *HostReport) error {
	if opts.DryRun {
		for _, action := range actions {
			if err := executeAction(action, host, "", opts, nil, nil, payloads, installationState, backups, report); err != nil {
				return err
			}
		}
		return nil
	}
	var changed []Action
	var deferred []Action
	for _, action := range actions {
		switch action.Class {
		case ActionCreate, ActionUpdate:
			changed = append(changed, action)
		case ActionModified:
			if !opts.Force {
				if err := executeAction(action, host, "", opts, nil, nil, payloads, installationState, backups, report); err != nil {
					return err
				}
				continue
			}
			appendUniqueString(&report.Modified, action.Path)
			changed = append(changed, action)
		case ActionOK:
			deferred = append(deferred, action)
		default:
			if err := executeAction(action, host, "", opts, nil, nil, payloads, installationState, backups, report); err != nil {
				return err
			}
		}
	}
	if len(changed) == 0 {
		for _, action := range deferred {
			if err := executeAction(action, host, "", opts, nil, nil, payloads, installationState, backups, report); err != nil {
				return err
			}
		}
		return nil
	}

	staged := make([]*stagedExtensionFile, 0, len(changed))
	createdDirs := make([]string, 0)
	cleanup := func() {
		for _, file := range staged {
			if file.temp != "" {
				_ = os.Remove(file.temp)
			}
		}
		removeCreatedDirs(createdDirs)
	}
	for _, action := range changed {
		file, err := stageExtensionFile(action, payloads, &createdDirs)
		if err != nil {
			cleanup()
			return err
		}
		staged = append(staged, file)
	}
	for _, file := range staged {
		if file.action.Class != ActionUpdate && file.action.Class != ActionModified {
			continue
		}
		if backups == nil {
			cleanup()
			return fmt.Errorf("backup store is unavailable for %s", file.target)
		}
		if err := backups.Snapshot(file.target); err != nil {
			cleanup()
			return err
		}
		report.BackedUp[file.action.Component] = backups.Dir()
	}

	ordered := extensionRenameOrder(staged)
	committed := make([]*stagedExtensionFile, 0, len(ordered))
	for _, file := range ordered {
		if err := os.Rename(file.temp, file.target); err != nil {
			rollbackErr := rollbackExtensionFiles(committed)
			cleanup()
			if rollbackErr != nil {
				return fmt.Errorf("replace %s: %w (rollback failed: %v)", file.target, err, rollbackErr)
			}
			return fmt.Errorf("replace %s: %w", file.target, err)
		}
		file.temp = ""
		committed = append(committed, file)
	}
	for _, file := range staged {
		recorded, err := recordAssetValue(installationState, host.Name, file.target, file.payload)
		if err != nil {
			return err
		}
		report.stateChanged = report.stateChanged || recorded
		appendUniqueString(&report.Written, file.action.Component)
	}
	report.stateChanged = true
	for _, action := range deferred {
		if err := executeAction(action, host, "", opts, nil, nil, payloads, installationState, backups, report); err != nil {
			return err
		}
	}
	return nil
}

func stageExtensionFile(action Action, payloads map[string]manifest.File, createdDirs *[]string) (*stagedExtensionFile, error) {
	payload, ok := payloads[action.Path]
	if !ok {
		return nil, fmt.Errorf("no manifest payload for %s", action.Path)
	}
	target := action.Path
	info, statErr := os.Lstat(target)
	existed := statErr == nil
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return nil, statErr
	}
	mode := payloadMode(payload.Source)
	var original []byte
	var originalMode os.FileMode
	if existed {
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("extension destination %s is not a regular file", target)
		}
		data, err := os.ReadFile(target)
		if err != nil {
			return nil, err
		}
		original = data
		originalMode = info.Mode().Perm()
		mode = originalMode
	}
	fsys, rel, err := assets.Tree(payload.Source)
	if err != nil {
		return nil, err
	}
	data, err := fs.ReadFile(fsys, rel)
	if err != nil {
		return nil, err
	}
	dir := filepath.Dir(target)
	if err := ensureDirTracked(dir, createdDirs); err != nil {
		return nil, err
	}
	temp, err := os.CreateTemp(dir, "."+filepath.Base(target)+".*.tmp")
	if err != nil {
		return nil, err
	}
	tempPath := temp.Name()
	fail := func(err error) (*stagedExtensionFile, error) {
		_ = temp.Close()
		_ = os.Remove(tempPath)
		return nil, err
	}
	if _, err := temp.Write(data); err != nil {
		return fail(err)
	}
	if err := temp.Chmod(mode); err != nil {
		return fail(err)
	}
	if err := temp.Sync(); err != nil {
		return fail(err)
	}
	if err := temp.Close(); err != nil {
		_ = os.Remove(tempPath)
		return nil, err
	}
	return &stagedExtensionFile{
		action: action, payload: payload, target: target, temp: tempPath,
		original: original, originalMode: originalMode, existed: existed,
	}, nil
}

// ensureDirTracked records every missing ancestor before MkdirAll so a partial failure can remove the directories
// this run created.
func ensureDirTracked(dir string, created *[]string) error {
	var missing []string
	current := dir
	for {
		info, err := os.Stat(current)
		if err == nil {
			if !info.IsDir() {
				return fmt.Errorf("%s is not a directory", current)
			}
			break
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		missing = append(missing, current)
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		current = parent
	}
	if len(missing) > 0 {
		*created = append(*created, missing...)
	}
	return os.MkdirAll(dir, 0o755)
}

func removeCreatedDirs(created []string) {
	seen := make(map[string]bool, len(created))
	unique := make([]string, 0, len(created))
	for _, dir := range created {
		if !seen[dir] {
			seen[dir] = true
			unique = append(unique, dir)
		}
	}
	sort.Slice(unique, func(i, j int) bool {
		if len(unique[i]) != len(unique[j]) {
			return len(unique[i]) > len(unique[j])
		}
		return unique[i] > unique[j]
	})
	for _, dir := range unique {
		_ = os.Remove(dir)
	}
}

func extensionRenameOrder(staged []*stagedExtensionFile) []*stagedExtensionFile {
	ordered := make([]*stagedExtensionFile, 0, len(staged))
	for _, file := range staged {
		if filepath.Base(file.target) != "index.ts" {
			ordered = append(ordered, file)
		}
	}
	for _, file := range staged {
		if filepath.Base(file.target) == "index.ts" {
			ordered = append(ordered, file)
		}
	}
	return ordered
}

func rollbackExtensionFiles(committed []*stagedExtensionFile) error {
	var firstErr error
	for i := len(committed) - 1; i >= 0; i-- {
		file := committed[i]
		if file.existed {
			if err := state.WriteAtomic(file.target, file.original); err != nil {
				if firstErr == nil {
					firstErr = fmt.Errorf("restore %s: %w", file.target, err)
				}
				continue
			}
			if err := os.Chmod(file.target, file.originalMode); err != nil && firstErr == nil {
				firstErr = fmt.Errorf("restore mode %s: %w", file.target, err)
			}
			continue
		}
		if err := os.Remove(file.target); err != nil && !errors.Is(err, os.ErrNotExist) && firstErr == nil {
			firstErr = fmt.Errorf("remove new %s: %w", file.target, err)
		}
	}
	return firstErr
}
