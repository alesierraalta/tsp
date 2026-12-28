package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/alesierraalta/tsp/internal/ci"
)

const (
	ciReaders     = 6                // requests at a time
	ciReadTimeout = 10 * time.Minute // the whole history
)

// runCI reads the history of a CI workflow and says why it is slow. It asks GitHub only questions: it starts, stops
// and writes nothing.
func runCI(args []string) int {
	fs := flag.NewFlagSet("ci", flag.ContinueOnError)
	cwd := fs.String("cwd", "", "repository whose CI is read (default: current directory)")
	workflow := fs.String("workflow", "", "workflow file, such as ci.yml (default: the only one there is)")
	count := fs.Int("runs", 100, "how many of the last successful runs to read")
	asJSON := fs.Bool("json", false, "print the report as JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "ci: unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	if *count < 1 || *count > 1000 {
		fmt.Fprintln(os.Stderr, "ci: --runs is between 1 and 1000")
		return 2
	}
	if _, err := exec.LookPath("gh"); err != nil {
		fmt.Fprintln(os.Stderr, "ci: gh is not installed; it is what reads the history from GitHub")
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), ciReadTimeout)
	defer cancel()
	gh := ciHistory{ctx: ctx, dir: *cwd}
	name, err := gh.workflow(*workflow)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ci:", err)
		return 2
	}
	runs, unread, err := gh.runs(name, *count)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ci:", err)
		return 2
	}
	report := ci.Read(runs)
	report.Workflow, report.UnreadRuns = name, unread
	if *asJSON {
		out, _ := json.MarshalIndent(report, "", "  ")
		return writeJSONDocument("ci", os.Stdout, out)
	}
	fmt.Print(ci.Text(report))
	return 0
}

// ciHistory reads GitHub Actions through gh, which knows the repository of the directory and the user's login.
type ciHistory struct {
	ctx context.Context
	dir string
}

func (h ciHistory) get(into any, resource string) error {
	cmd := exec.CommandContext(h.ctx, "gh", "api", "--method", "GET", "repos/{owner}/{repo}/actions/"+resource)
	cmd.Dir = h.dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		why, _, _ := strings.Cut(strings.TrimSpace(stderr.String()), "\n")
		return fmt.Errorf("gh could not read %s: %v: %s", resource, err, why)
	}
	if err := json.Unmarshal(out, into); err != nil {
		return fmt.Errorf("gh answered %s with something that is not its JSON: %v", resource, err)
	}
	return nil
}

func (h ciHistory) workflow(asked string) (string, error) {
	if asked != "" {
		return path.Base(asked), nil
	}
	var list struct {
		Workflows []struct{ Path, State string }
	}
	if err := h.get(&list, "workflows?per_page=100"); err != nil {
		return "", err
	}
	var names []string
	for _, w := range list.Workflows {
		if w.State == "active" {
			names = append(names, path.Base(w.Path))
		}
	}
	switch len(names) {
	case 0:
		return "", fmt.Errorf("this repository has no active workflow")
	case 1:
		return names[0], nil
	}
	return "", fmt.Errorf("this repository has %d workflows; name one with --workflow: %s", len(names), strings.Join(names, ", "))
}

// runs reads the last successful runs with their jobs. A run whose jobs could not be read is returned apart, by ID.
func (h ciHistory) runs(workflow string, count int) ([]ci.Run, []int64, error) {
	var runs []ci.Run
	var attempts []int
	for page := 1; len(runs) < count; page++ {
		var list struct {
			Runs []struct {
				ci.Run
				Attempt int `json:"run_attempt"`
			} `json:"workflow_runs"`
		}
		if err := h.get(&list, fmt.Sprintf("workflows/%s/runs?status=success&per_page=100&page=%d", workflow, page)); err != nil {
			return nil, nil, err
		}
		for _, r := range list.Runs {
			if len(runs) < count {
				runs, attempts = append(runs, r.Run), append(attempts, r.Attempt)
			}
		}
		if len(list.Runs) < 100 {
			break
		}
	}
	errs := make([]error, len(runs))
	slots := make(chan struct{}, ciReaders)
	var wg sync.WaitGroup
	for i := range runs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			runs[i].Jobs, errs[i] = h.jobs(runs[i].ID, attempts[i])
		}()
	}
	wg.Wait()
	var read []ci.Run
	var unread []int64
	var first error
	for i, r := range runs {
		if errs[i] == nil {
			read = append(read, r)
			continue
		}
		unread = append(unread, r.ID)
		if first == nil {
			first = errs[i]
		}
	}
	if len(read) == 0 && first != nil {
		return nil, nil, first
	}
	return read, unread, nil
}

// jobs reads the jobs that ran. A skipped one has times that mean nothing.
func (h ciHistory) jobs(run int64, attempt int) ([]ci.Job, error) {
	var ran []ci.Job
	for page := 1; ; page++ {
		var list struct {
			Jobs []struct {
				ci.Job
				Conclusion string `json:"conclusion"`
			} `json:"jobs"`
		}
		if err := h.get(&list, fmt.Sprintf("runs/%d/attempts/%d/jobs?per_page=100&page=%d", run, max(1, attempt), page)); err != nil {
			return nil, err
		}
		for _, j := range list.Jobs {
			if j.Conclusion == "success" {
				ran = append(ran, j.Job)
			}
		}
		if len(list.Jobs) < 100 {
			return ran, nil
		}
	}
}
