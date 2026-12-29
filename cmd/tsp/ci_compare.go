package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/alesierraalta/tsp/internal/ci"
)

// ciHistoryRuns is how many runs before the change say what this CI usually takes.
const ciHistoryRuns = 30

// runCICompare says whether the runs after a change are faster than those before it, or that it cannot be told.
func runCICompare(args []string) int {
	fs := flag.NewFlagSet("ci compare", flag.ContinueOnError)
	cwd := fs.String("cwd", "", "repository whose CI is read (default: current directory)")
	workflow := fs.String("workflow", "", "workflow file, such as ci.yml (default: the only one there is)")
	before := fs.String("before", "", "runs before the change: run numbers or branches, separated by commas")
	after := fs.String("after", "", "runs after the change, named the same way")
	asJSON := fs.Bool("json", false, "print the answer as JSON")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	fail := func(err any) int {
		fmt.Fprintln(os.Stderr, "ci compare:", err)
		return 2
	}
	if fs.NArg() > 0 {
		return fail(fmt.Sprintf("unexpected argument %q", fs.Arg(0)))
	}
	if strings.TrimSpace(*before) == "" || strings.TrimSpace(*after) == "" {
		return fail("--before and --after name the runs to compare: run numbers or branches, separated by commas")
	}
	if _, err := exec.LookPath("gh"); err != nil {
		return fail("gh is not installed; it is what reads the runs from GitHub")
	}
	ctx, cancel := context.WithTimeout(context.Background(), ciReadTimeout)
	defer cancel()
	gh := ciHistory{ctx: ctx, dir: *cwd}
	name, err := gh.workflow(*workflow)
	if err != nil {
		return fail(err)
	}
	was, err := gh.side(name, *before)
	if err != nil {
		return fail(err)
	}
	is, err := gh.side(name, *after)
	if err != nil {
		return fail(err)
	}
	for id := range was.ids {
		if is.ids[id] {
			return fail(fmt.Sprintf("run %d is on both sides", id))
		}
	}
	usual, err := gh.usual(name, was, is)
	answer := ci.Compare(was.Side, is.Side, usual)
	answer.Workflow = name
	if err != nil {
		answer.Notes = append(answer.Notes, "the history could not be read, so nothing says whether the runs before stand for it: "+err.Error())
	}
	return writeCIComparison(answer, *asJSON)
}

func writeCIComparison(answer ci.Comparison, asJSON bool) int {
	exit := 0
	if answer.Verdict == ci.CannotTell {
		exit = 1
	}
	if asJSON {
		out, _ := json.MarshalIndent(answer, "", "  ")
		if code := writeJSONDocument("ci compare", os.Stdout, out); code != 0 {
			return code
		}
		return exit
	}
	fmt.Print(ci.CompareText(answer))
	return exit
}

// ciSide is a group of runs with what is needed to find those that came before it.
type ciSide struct {
	ci.Side
	ids   map[int64]bool
	first time.Time
}

type ciRunHead struct {
	ID         int64     `json:"id"`
	Attempt    int       `json:"run_attempt"`
	Created    time.Time `json:"created_at"`
	Status     string    `json:"status"`
	Conclusion string    `json:"conclusion"`
}

// side reads every attempt of the runs asked for. A run named twice counts once.
func (h ciHistory) side(workflow, asked string) (ciSide, error) {
	s := ciSide{Side: ci.Side{Asked: asked}, ids: map[int64]bool{}}
	var heads []ciRunHead
	for word := range strings.SplitSeq(asked, ",") {
		found, err := h.heads(workflow, strings.TrimSpace(word))
		if err != nil {
			return s, err
		}
		for _, r := range found {
			if s.ids[r.ID] {
				continue
			}
			s.ids[r.ID] = true
			heads = append(heads, r)
			if s.first.IsZero() || r.Created.Before(s.first) {
				s.first = r.Created
			}
		}
	}
	h.attempts(&s, heads)
	return s, nil
}

// heads finds the runs a word names: a number is one run, anything else a branch.
func (h ciHistory) heads(workflow, word string) ([]ciRunHead, error) {
	if word == "" {
		return nil, nil
	}
	if id, err := strconv.ParseInt(word, 10, 64); err == nil {
		var one ciRunHead
		err := h.get(&one, fmt.Sprintf("runs/%d", id))
		return []ciRunHead{one}, err
	}
	var list struct {
		Runs []ciRunHead `json:"workflow_runs"`
	}
	if err := h.get(&list, fmt.Sprintf("workflows/%s/runs?branch=%s&per_page=100", workflow, url.QueryEscape(word))); err != nil {
		return nil, err
	}
	if len(list.Runs) == 0 {
		return nil, fmt.Errorf("%s has no run of %s", word, workflow)
	}
	return list.Runs, nil
}

type ciAttempt struct {
	run        int64
	number     int
	known      bool
	status     string
	conclusion string
	seconds    float64
	why        string
}

// attempts times every attempt of the runs. One that did not end well, or could not be read, is left out by name.
func (h ciHistory) attempts(s *ciSide, heads []ciRunHead) {
	var all []ciAttempt
	for _, r := range heads {
		last := max(1, r.Attempt)
		for n := 1; n <= last; n++ {
			a := ciAttempt{run: r.ID, number: n}
			if n == last && r.Status != "" {
				a.known, a.status, a.conclusion = true, r.Status, r.Conclusion
			}
			all = append(all, a)
		}
	}
	ciEach(len(all), func(i int) { h.timeAttempt(&all[i]) })
	for _, a := range all {
		if a.why != "" {
			s.LeftOut = append(s.LeftOut, ci.Untimed{Run: a.run, Attempt: a.number, Why: a.why})
			continue
		}
		s.Runs = append(s.Runs, ci.Timed{Run: a.run, Attempt: a.number, Seconds: a.seconds})
	}
}

func (h ciHistory) timeAttempt(a *ciAttempt) {
	if !a.known {
		var head ciRunHead
		if err := h.get(&head, fmt.Sprintf("runs/%d/attempts/%d", a.run, a.number)); err != nil {
			a.why = "could not be read"
			return
		}
		a.status, a.conclusion = head.Status, head.Conclusion
	}
	if a.status != "completed" {
		a.why = "has not ended"
		return
	}
	if a.conclusion != "success" {
		a.why = "ended in " + a.conclusion
		return
	}
	jobs, err := h.jobs(a.run, a.number)
	if err != nil || len(jobs) == 0 {
		a.why = "could not be read"
		return
	}
	a.seconds = ci.Run{Jobs: jobs}.Total()
}

// usual is the seconds of the successful runs created before the first run of either group.
func (h ciHistory) usual(workflow string, before, after ciSide) ([]float64, error) {
	first := after.first
	if !before.first.IsZero() && (first.IsZero() || before.first.Before(first)) {
		first = before.first
	}
	runs, _, err := h.runs(workflow+"/runs?created="+url.QueryEscape("<"+first.Format(time.RFC3339))+"&", ciHistoryRuns)
	if err != nil {
		return nil, err
	}
	var out []float64
	for _, r := range runs {
		if len(r.Jobs) > 0 && !before.ids[r.ID] && !after.ids[r.ID] {
			out = append(out, r.Total())
		}
	}
	return out, nil
}

// ciEach runs work for 0..n-1, a few at a time. Each call owns its own index.
func ciEach(n int, work func(i int)) {
	slots := make(chan struct{}, ciReaders)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			work(i)
		})
	}
	wg.Wait()
}
