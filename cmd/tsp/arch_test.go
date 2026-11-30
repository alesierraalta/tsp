package main

import (
	"os"
	"path/filepath"
	"testing"
)

// archWrite puts a file into a fixture repository, failing the test when it cannot.
func archWrite(t *testing.T, dir, name, body string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// archRepo lays out a module with a declaration and returns its directory, leaving the caller to write
// the change that the probe will blame.
func archRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	write := func(name, body string) { archWrite(t, dir, name, body) }
	write("go.mod", "module example.com/m\n\ngo 1.24\n")
	write(".tsp-arch.json", `{"layers":[
		{"name":"svc","paths":["svc/"],"imports":["example.com/m/svc"]},
		{"name":"cmd","paths":["cmd/"],"imports":["example.com/m/cmd"]}],
		"forbid":[{"from":"svc","to":"cmd","why":"a service must not reach into the command line"}]}`)
	write("svc/svc.go", "package svc\n\n// Name is a service name.\nconst Name = \"svc\"\n")
	write("cmd/root.go", "package cmd\n\n// Root is a command.\nconst Root = \"root\"\n")
	verifyGit(t, dir, "init", "-q")
	verifyGit(t, dir, "add", "-A")
	verifyGit(t, dir, "-c", "user.name=tsp", "-c", "user.email=tsp@example.com", "commit", "-qm", "init")
	return dir
}

// TestProbeArchExitCodes pins the probe's contract: 1 when the change added a refused edge, 0 when it
// added none, and 2 when nothing could be measured — never 0 for an unmeasurable run.
func TestProbeArchExitCodes(t *testing.T) {
	t.Run("a refused edge is a finding", func(t *testing.T) {
		dir := archRepo(t)
		if err := os.WriteFile(filepath.Join(dir, "svc", "svc.go"), []byte("package svc\n\nimport \"example.com/m/cmd\"\n\nconst Name = \"svc\" + cmd.Root\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if code := runProbeArch([]string{"--cwd", dir}); code != 1 {
			t.Fatalf("exit = %d, want 1 for a forbidden edge", code)
		}
	})

	t.Run("an untouched edge stays quiet", func(t *testing.T) {
		dir := archRepo(t)
		if err := os.WriteFile(filepath.Join(dir, "cmd", "root.go"), []byte("package cmd\n\n// Root is a command.\nconst Root = \"root2\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if code := runProbeArch([]string{"--cwd", dir}); code != 0 {
			t.Fatalf("exit = %d, want 0 when the change added no refused edge", code)
		}
	})

	t.Run("no declaration measures nothing", func(t *testing.T) {
		dir := archRepo(t)
		if err := os.Remove(filepath.Join(dir, ".tsp-arch.json")); err != nil {
			t.Fatal(err)
		}
		if code := runProbeArch([]string{"--cwd", dir}); code != 2 {
			t.Fatalf("exit = %d, want 2 when no rule can be enforced", code)
		}
	})

	// A valid but narrower selector must not hide another selector that silently lost coverage.
	for name, imports := range map[string]string{
		"a selector that names nothing measures nothing": `"example.com/m/command"`,
		"a live selector does not mask a dead selector":  `"example.com/m/cmd/util", "example.com/m/command"`,
	} {
		t.Run(name, func(t *testing.T) {
			dir := archRepo(t)
			rules := `{"layers":[
			{"name":"svc","paths":["svc/"],"imports":["example.com/m/svc"]},
			{"name":"cmd","paths":["cmd/"],"imports":[` + imports + `]}],
			"forbid":[{"from":"svc","to":"cmd","why":"a service must not reach into the command line"}]}`
			archWrite(t, dir, ".tsp-arch.json", rules)
			archWrite(t, dir, "cmd/util/util.go", "package util\n")
			archWrite(t, dir, "svc/svc.go", "package svc\n\nimport \"example.com/m/cmd\"\n\nconst Name = \"svc\" + cmd.Root\n")
			if code := runProbeArch([]string{"--cwd", dir}); code != 2 {
				t.Fatalf("exit = %d, want 2 when a rule's selector matches no package", code)
			}
		})
	}

	// The selector names a package, so a similarly named package is not it: the rule would judge an
	// import that cannot exist, which is unmeasurable, never a finding.
	t.Run("a similarly named package is not the selector", func(t *testing.T) {
		dir := archRepo(t)
		if err := os.Remove(filepath.Join(dir, "cmd", "root.go")); err != nil {
			t.Fatal(err)
		}
		archWrite(t, dir, "cmdwide/root.go", "package cmdwide\n\nconst Root = \"root\"\n")
		rules := `{"layers":[
		{"name":"svc","paths":["svc/"],"imports":["example.com/m/svc"]},
		{"name":"cmd","paths":["cmdwide/"],"imports":["example.com/m/cmd"]}],
		"forbid":[{"from":"svc","to":"cmd","why":"a service must not reach into the command line"}]}`
		archWrite(t, dir, ".tsp-arch.json", rules)
		archWrite(t, dir, "svc/svc.go", "package svc\n\nimport \"example.com/m/cmd\"\n\nconst Name = \"svc\" + cmd.Root\n")
		if code := runProbeArch([]string{"--cwd", dir}); code != 2 {
			t.Fatalf("exit = %d, want 2 when the selector names no package", code)
		}
	})

	// Documentation under the selector's path is not a package either: nothing imports it.
	t.Run("a document at the selector is not a package", func(t *testing.T) {
		dir := archRepo(t)
		if err := os.Remove(filepath.Join(dir, "cmd", "root.go")); err != nil {
			t.Fatal(err)
		}
		archWrite(t, dir, "cmd/README.md", "# cmd\n")
		rules := `{"layers":[
		{"name":"svc","paths":["svc/"],"imports":["example.com/m/svc"]},
		{"name":"cmd","paths":["cmd/"],"imports":["example.com/m/cmd"]}],
		"forbid":[{"from":"svc","to":"cmd","why":"a service must not reach into the command line"}]}`
		archWrite(t, dir, ".tsp-arch.json", rules)
		archWrite(t, dir, "svc/svc.go", "package svc\n\nimport \"example.com/m/cmd\"\n\nconst Name = \"svc\" + cmd.Root\n")
		if code := runProbeArch([]string{"--cwd", dir}); code != 2 {
			t.Fatalf("exit = %d, want 2 when the selector names no package", code)
		}
	})

	// A Go import lands in a layer by import prefix, so a Go rule whose destination declares no import
	// selector can never recognise one, and the same forbidden import must not read as clean.
	t.Run("a Go destination without an import selector measures nothing", func(t *testing.T) {
		dir := archRepo(t)
		rules := `{"layers":[
		{"name":"svc","paths":["svc/"],"imports":["example.com/m/svc"]},
		{"name":"cmd","paths":["cmd/"]}],
		"forbid":[{"from":"svc","to":"cmd","why":"a service must not reach into the command line"}]}`
		archWrite(t, dir, ".tsp-arch.json", rules)
		archWrite(t, dir, "svc/svc.go", "package svc\n\nimport \"example.com/m/cmd\"\n\nconst Name = \"svc\" + cmd.Root\n")
		if code := runProbeArch([]string{"--cwd", dir}); code != 2 {
			t.Fatalf("exit = %d, want 2 when a Go rule's destination has no import selector", code)
		}
	})

	// A destination selector this checkout has no authority over — an external dependency, or a package of a
	// nested module under its own go.mod — is not a typo, and the change is still judged as before.
	t.Run("a destination beyond this checkout is not a typo", func(t *testing.T) {
		for _, c := range []struct {
			name, rules, change string
			files               map[string]string
			want                int
		}{
			{
				name: "an external dependency",
				rules: `{"layers":[
		{"name":"svc","paths":["svc/"],"imports":["example.com/m/svc"]},
		{"name":"cmd","paths":["cmd/"],"imports":["golang.org/x/sync/errgroup"]}],
		"forbid":[{"from":"svc","to":"cmd","why":"a service must not reach into the command line"}]}`,
				change: "example.com/m/cmd",
				want:   0,
			},
			{
				name: "a nested module",
				rules: `{"layers":[
		{"name":"svc","paths":["svc/"],"imports":["example.com/m/svc"]},
		{"name":"cmd","paths":["cmd/"],"imports":["example.com/m/nested/v2/db"]}],
		"forbid":[{"from":"svc","to":"cmd","why":"a service must not reach into the command line"}]}`,
				change: "example.com/m/nested/v2/db",
				files: map[string]string{
					"nested/go.mod":   "module example.com/m/nested/v2\n\ngo 1.24\n",
					"nested/db/db.go": "package db\n\n// Name is a database name.\nconst Name = \"db\"\n",
				},
				want: 1,
			},
		} {
			t.Run(c.name, func(t *testing.T) {
				dir := archRepo(t)
				for name, body := range c.files {
					archWrite(t, dir, name, body)
				}
				archWrite(t, dir, ".tsp-arch.json", c.rules)
				archWrite(t, dir, "svc/svc.go", "package svc\n\nimport \""+c.change+"\"\n\nconst Name = \"svc\"\n")
				if code := runProbeArch([]string{"--cwd", dir}); code != c.want {
					t.Fatalf("exit = %d, want %d for %s", code, c.want, c.name)
				}
			})
		}
	})

	t.Run("a stray argument is a usage error", func(t *testing.T) {
		if code := runProbeArch([]string{"--cwd", t.TempDir(), "extra"}); code != 2 {
			t.Fatalf("exit = %d, want 2 for an unexpected argument", code)
		}
	})
}
