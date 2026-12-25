package findings

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/alesierraalta/tsp/internal/plan"
)

// followPlan moves the plan's rows with what this review proved, and returns one line per row left contradicting
// it. Only the plan dirtyTree ignores is written, so following it never dirties the tree or opens a round.
func followPlan(top string, records []Finding) []string {
	path, err := ignoredPlanPath(top)
	if err != nil || path == "" || resolvedInRepo(top, path) == "" {
		return nil
	}
	proven := make([]plan.Proven, 0, len(records))
	for _, f := range records {
		status := ""
		switch f.Status {
		case "fixed", "rejected", "open":
			status = f.Status
		case "regressed":
			status = "open"
		}
		test := f.Test
		// Go and pytest ids are recorded qualified by what the file already says; plans name the function.
		if i := strings.LastIndex(test, ".Test"); i >= 0 && strings.HasSuffix(f.File, "_test.go") {
			test = test[i+1:]
		}
		if path, name, ok := strings.Cut(test, "::"); ok && strings.HasSuffix(path, ".py") {
			test = name
		}
		reason := ""
		if f.Verdict != nil {
			reason = f.Verdict.Reason
		}
		proven = append(proven, plan.Proven{File: f.File, Test: test, Status: status, Reason: reason})
	}
	var notes []string
	// `plan settle` refuses to write a plan git ignores, so no command is suggested for one.
	hidden := ignored(top, path)
	for _, row := range plan.Follow(filepath.Join(top, filepath.FromSlash(path)), proven) {
		note := fmt.Sprintf("%s row %s is out of date", path, row.ID)
		switch {
		case row.ReadOnly:
			note += fmt.Sprintf(" (%s): the plan is not writable", row.Status)
		case hidden:
			note += fmt.Sprintf(" (%s): git ignores the plan, so `tsp plan settle` would refuse it", row.Status)
		case row.Refused != "":
			note += fmt.Sprintf(" (%s): `tsp plan settle` would refuse it: %s", row.Status, row.Refused)
		default:
			command := fmt.Sprintf("tsp plan settle --id %s --status %s", row.ID, row.Status)
			if row.Status == "rejected" {
				command += " --reason " + shellQuote(strings.Join(strings.Fields(row.Reason), " "))
			}
			note += ": run `" + command + "`"
		}
		notes = append(notes, note)
	}
	return notes
}
