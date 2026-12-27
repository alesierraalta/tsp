package bench

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

var (
	pythonMissingModuleRe = regexp.MustCompile(`No module named ['"]([^'"]+)['"]`)
	pythonMissingNameRe   = regexp.MustCompile(`cannot import name ['"]([^'"]+)['"] from (?:partially initialized module )?['"]([^'"]+)['"]`)
)

// pythonNewCode names the missing names and modules in uncollected Python collection errors that the
// working tree defines. The files stay in uncollected with their own reason so no reader can mistake them
// for tested files, while new_code says why the base tree could not judge them.
func pythonNewCode(root string, uncollected []Uncollected) (targets []string) {
	seen := map[string]bool{}
	for _, u := range uncollected {
		if target := pythonNewCodeTarget(root, u.Reason); target != "" && !seen[target] {
			seen[target] = true
			targets = append(targets, target)
		}
	}
	sort.Strings(targets)
	return targets
}

func pythonNewCodeTarget(root, reason string) string {
	if m := pythonMissingNameRe.FindStringSubmatch(reason); m != nil {
		if pythonModuleDefinesName(root, m[2], m[1]) {
			return m[1]
		}
		return ""
	}
	if m := pythonMissingModuleRe.FindStringSubmatch(reason); m != nil {
		if pythonDefinesModule(root, m[1]) {
			return m[1]
		}
	}
	return ""
}

func validPythonModuleParts(module string) ([]string, bool) {
	parts := strings.Split(module, ".")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || strings.ContainsAny(part, `/\`) {
			return nil, false
		}
	}
	return parts, true
}

// pythonModulePaths locates a module in the working tree's import roots: its source file, or its package
// directory and __init__.py. A module name that names something outside the roots resolves to nothing.
func pythonModulePaths(root, module string) (files, dirs []string) {
	parts, ok := validPythonModuleParts(module)
	if !ok {
		return nil, nil
	}
	for _, importRoot := range pythonImportRoots(root) {
		base := filepath.Join(append([]string{importRoot}, parts...)...)
		files, dirs = addPythonModulePath(files, dirs, base)
	}
	return files, dirs
}

func addPythonModulePath(files, dirs []string, base string) ([]string, []string) {
	if st, err := os.Stat(base + ".py"); err == nil && !st.IsDir() {
		files = append(files, base+".py")
	}
	if st, err := os.Stat(base); err == nil && st.IsDir() {
		dirs = append(dirs, base)
		if init := filepath.Join(base, "__init__.py"); fileExists(init) {
			files = append(files, init)
		}
	}
	return files, dirs
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func pythonDefinesModule(root, module string) bool {
	files, dirs := pythonModulePaths(root, module)
	if len(files) > 0 {
		return true
	}
	for _, dir := range dirs {
		if pythonPackageDir(dir) {
			return true
		}
	}
	return false
}

func pythonModuleDefinesName(root, module, name string) bool {
	if !validPythonName(name) {
		return false
	}
	files, dirs := pythonModulePaths(root, module)
	for _, file := range files {
		body, err := os.ReadFile(file)
		if err == nil && pythonSourceDefinesName(string(body), name) {
			return true
		}
	}
	return pythonSubmoduleDefinesName(dirs, name)
}

func validPythonName(name string) bool {
	return name != "" && !strings.ContainsAny(name, `/\`+"\n")
}

func pythonSubmoduleDefinesName(dirs []string, name string) bool {
	for _, dir := range dirs {
		sub := filepath.Join(dir, name)
		if fileExists(sub + ".py") {
			return true
		}
		if st, err := os.Stat(sub); err == nil && st.IsDir() && pythonPackageDir(sub) {
			return true
		}
		if fileExists(filepath.Join(sub, "__init__.py")) {
			return true
		}
	}
	return false
}

func pythonSourceDefinesName(body, name string) bool {
	q := regexp.QuoteMeta(name)
	pattern := `(?m)^[ \t]*(?:(?:async[ \t]+)?def|class)[ \t]+` + q + `\b` +
		`|^[ \t]*` + q + `[ \t]*(?::[^=\n]*)?=` +
		`|^[ \t]*` + q + `[ \t]*:` +
		`|^[ \t]*from[ \t]+\S+[ \t]+import[ \t]+.*\bas[ \t]+` + q + `\b` +
		`|^[ \t]*import[ \t]+.*\bas[ \t]+` + q + `\b`
	return regexp.MustCompile(pattern).MatchString(body)
}
