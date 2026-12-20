// tsp is a deterministic companion for the testing discipline: it installs the skills,
// wires the Stop hook that keeps them invoked, and reports what the environment can do.
package main

import (
	"flag"
	"fmt"

	"github.com/alesierraalta/tsp/internal/buildinfo"
	"github.com/alesierraalta/tsp/internal/feature"
	"github.com/alesierraalta/tsp/internal/feedback"
	"github.com/alesierraalta/tsp/internal/sanitize"
	"os"
	"strings"
	"time"
)

// exitArtifact is what the CLI returns when its machine-readable output could not be written: the run

// feedbackRepeatWindow is how close in time a report may follow an identical-looking last report before
// the operator is told it may be a duplicate submission.
const feedbackRepeatWindow = 30 * time.Minute

// runFeedback is the destination the gate's Stop offer never had: --template hands the operator a
// fillable report, --file records it, and review actions read or acknowledge a pending snapshot.
func runFeedback(args []string) int {
	fs := flag.NewFlagSet("feedback", flag.ContinueOnError)
	configDir := fs.String("config-dir", defaultConfigDir(), "Claude config directory")
	template := fs.Bool("template", false, "print a fillable skeleton and write nothing")
	file := fs.String("file", "", "submit the report written in this file")
	plan := fs.String("plan", "", "repository-relative plan path the report is about")
	summary := fs.Bool("summary", false, "read the all-history summary without moving the review cursor")
	pending := fs.Bool("pending", false, "print reports appended since the review cursor")
	markReviewed := fs.String("mark-reviewed", "", "acknowledge the exact review snapshot token")
	if code, ok := parseFlags(fs, args); !ok {
		return code
	}
	fileSet := flagSet(fs, "file")
	if fileSet && *file == "" {
		fmt.Fprintln(os.Stderr, "feedback: --file requires a path")
		return 2
	}
	markReviewedSet := flagSet(fs, "mark-reviewed")
	if markReviewedSet && strings.TrimSpace(*markReviewed) == "" {
		fmt.Fprintln(os.Stderr, "feedback: --mark-reviewed requires a non-empty token")
		return 2
	}
	if (*pending || markReviewedSet) && (*template || fileSet || *summary || flagSet(fs, "plan")) {
		fmt.Fprintln(os.Stderr, "feedback: --pending and --mark-reviewed cannot be combined with --template, --file, --plan, or --summary")
		return 2
	}
	actions := 0
	for _, active := range []bool{*template, fileSet, *summary, *pending, markReviewedSet} {
		if active {
			actions++
		}
	}
	if actions > 1 {
		fmt.Fprintln(os.Stderr, "feedback: choose only one action")
		return 2
	}
	switch {
	case *template:
		// A skeleton --file would refuse is three calls spent learning what one can say: with feedback
		// disabled there is no retrospective to record, and asking for the template is not an error.
		if enabled, err := feature.Enabled("feedback"); err != nil || !enabled {
			fmt.Println("feedback is disabled, so there is nothing to record: skip the retrospective. Enable it with: tsp feature enable feedback")
			return 0
		}
		fmt.Print(feedback.Template(feedback.Report{
			TS:    time.Now().UTC().Format(time.RFC3339),
			Repo:  feedback.RepoRoot("."),
			Plan:  *plan,
			Skill: feedback.EmbeddedSkillIdentity(),
			Build: buildinfo.String(),
		}))
		return 0
	case fileSet:
		raw, err := os.ReadFile(*file)
		if err != nil {
			fmt.Fprintln(os.Stderr, "feedback:", err)
			return 1
		}
		r, err := feedback.Parse(string(raw))
		if err != nil {
			fmt.Fprintln(os.Stderr, "feedback:", err)
			return 2
		}
		if *plan != "" {
			r.Plan = *plan
		}
		if strings.TrimSpace(r.Plan) == "" {
			r.Plan = feedback.NotGiven
		}
		if r.Plan == feedback.NotGiven {
			fmt.Fprintln(os.Stderr, "feedback: warning: the report names no plan (plan: (not given)), so it cannot be joined to the plan it graded; pass --plan <path>. It was recorded anyway")
		}
		// Read before recording: once the report lands, it is the last report it would be compared with.
		repeats, _ := feedback.Repeats(*configDir, r, feedbackRepeatWindow)
		if err := feedback.Record(*configDir, r); err != nil {
			fmt.Fprintln(os.Stderr, "feedback:", err)
			return 1
		}
		if repeats {
			fmt.Fprintf(os.Stderr, "feedback: warning: this report repeats the repository, plan and verdict of the last report, recorded within %s; it was recorded anyway\n", feedbackRepeatWindow)
		}
		recordedRepo := r.Repo
		if r.Repo != "" {
			recordedRepo = "repo-unsealed"
			if key, err := sanitize.LoadKey(*configDir); err == nil {
				recordedRepo = key.ID("repo", r.Repo)
			}
			if resolved, ok := sanitize.Resolve(sanitize.TelemetryDir(*configDir), recordedRepo); ok {
				recordedRepo = resolved
			} else {
				recordedRepo += " (local map unavailable)"
			}
		}
		fmt.Printf("recorded %s feedback for %s\n", r.Verdict, recordedRepo)
		return 0
	case *pending:
		batch, err := feedback.Pending(*configDir)
		if err != nil {
			fmt.Fprintln(os.Stderr, "feedback:", err)
			return 1
		}
		fmt.Printf("run feedback: %d report(s)\n", batch.SnapshotCount)
		if batch.Initialized {
			fmt.Printf(
				"first-use review baseline established: %d existing report(s); historical reports were not included\n",
				batch.BaselineCount,
			)
			fmt.Println("no pending reports")
			return 0
		}
		if len(batch.Reports) == 0 {
			fmt.Println("no pending reports")
			return 0
		}
		for _, report := range batch.Reports {
			fmt.Printf(
				"ts: %s\nrepo: %s\nplan: %s\nskill: %s\nbuild: %s\npaid: %s\ncost: %s\nreason: %s\nverdict: %s\nguess: %s\nfreeform: %s\n\n",
				report.TS, report.Repo, report.Plan, report.Skill, report.Build, report.Paid, report.Cost,
				report.Reason, report.Verdict, report.Guess, report.Freeform,
			)
		}
		fmt.Printf("review token: %s\n", batch.Token)
		return 0
	case markReviewedSet:
		mark, err := feedback.MarkReviewed(*configDir, *markReviewed)
		if err != nil {
			fmt.Fprintln(os.Stderr, "feedback:", err)
			return 1
		}
		fmt.Printf("marked %d new report(s) as reviewed\n", mark.NewlyReviewed)
		return 0
	default:
		_ = *summary // --summary and no flags are the same cheapest path to the answer
		out, err := feedback.Summary(*configDir)
		if err != nil {
			fmt.Fprintln(os.Stderr, "feedback:", err)
			return 1
		}
		fmt.Print(out)
		pendingCount, err := feedback.PendingCount(*configDir)
		if err != nil {
			fmt.Fprintln(os.Stderr, "feedback:", err)
			return 1
		}
		fmt.Printf("\npending review: %d report(s) since the review cursor; read them with `tsp feedback --pending`\n", pendingCount)
		return 0
	}
}
