package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/alesierraalta/tsp/internal/impact"
)

func runImpact(args []string) int {
	fs := flag.NewFlagSet("impact", flag.ContinueOnError)
	cwd := fs.String("cwd", "", "repository to read (default: current directory)")
	base := fs.String("base", "", "commit the change is measured from")
	checkedPath := fs.String("checked", "", "file naming, one per line, the dependants this run has already probed")
	asJSON := fs.Bool("json", false, "print the report as JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*base) == "" {
		fmt.Fprintln(os.Stderr, "impact: --base names the commit the change is measured from")
		return 2
	}
	dir := *cwd
	if dir == "" {
		dir = "."
	}
	git := func(args ...string) (string, error) {
		out, err := exec.Command("git", append([]string{"-C", dir, "-c", "core.fsmonitor=false"}, args...)...).Output()
		return string(out), err
	}
	rootOut, err := git("rev-parse", "--show-toplevel")
	if err != nil {
		fmt.Fprintf(os.Stderr, "impact: %s is not inside a git repository\n", dir)
		return 2
	}
	root := strings.TrimSpace(rootOut)
	git = func(args ...string) (string, error) {
		out, err := exec.Command("git", append([]string{"-C", root, "-c", "core.fsmonitor=false"}, args...)...).Output()
		return string(out), err
	}
	if _, err := git("rev-parse", "--verify", "--quiet", *base+"^{commit}"); err != nil {
		fmt.Fprintf(os.Stderr, "impact: base %q does not name a commit\n", *base)
		return 2
	}
	deps := impact.Deps{Git: git}
	// The index is the database, not the directory: a repository may track .codegraph/.gitignore, so the directory
	// exists in every clone while no index was ever built there.
	if st, err := os.Stat(filepath.Join(root, ".codegraph", "codegraph.db")); err == nil && st.Mode().IsRegular() {
		if cg, err := exec.LookPath("codegraph"); err == nil {
			deps.Callers = func(symbol string) ([]impact.Symbol, error) {
				out, err := exec.Command(cg, "callers", "--json", "--limit", "200", "--path", root, symbol).Output()
				if err != nil {
					return nil, err
				}
				return impact.CodeGraphCallers(out)
			}
		}
	}
	checked := map[string]bool{}
	if *checkedPath != "" {
		raw, err := os.ReadFile(*checkedPath)
		if err != nil {
			fmt.Fprintln(os.Stderr, "impact:", err)
			return 2
		}
		for _, line := range strings.Split(string(raw), "\n") {
			if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
				checked[line] = true
			}
		}
	}
	changed, err := impact.Changed(root, *base, deps)
	if err != nil {
		fmt.Fprintln(os.Stderr, "impact:", err)
		return 2
	}
	report := impact.Build(root, changed, checked, deps)
	if *asJSON {
		out, _ := json.MarshalIndent(report, "", "  ")
		if code := writeJSONDocument("impact", os.Stdout, out); code != 0 {
			return code
		}
		return impact.Exit(report)
	}
	fmt.Println("source:", report.Source)
	for _, e := range report.Errors {
		fmt.Println("error:", e)
	}
	fmt.Println("changed:", strings.Join(report.Changed, ", "))
	for _, group := range []struct {
		title   string
		checked bool
	}{{"unchecked dependants", false}, {"checked dependants", true}} {
		fmt.Println(group.title + ":")
		for _, d := range report.Dependants {
			if d.Checked != group.checked {
				continue
			}
			marks := []string{}
			if d.Unchanged {
				marks = append(marks, "unchanged")
			}
			if d.Public {
				marks = append(marks, "public")
			}
			fmt.Printf("  %s:%d %s (calls %s) %s\n", d.File, d.Line, d.Symbol, d.Of, strings.Join(marks, " "))
		}
	}
	return impact.Exit(report)
}
