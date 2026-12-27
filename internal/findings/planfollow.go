package findings

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/alesierraalta/tsp/internal/plan"
)

// followPlan moves the plan's rows with what this review proved, and returns one line naming the rows it wrote and
// one per row left contradicting it, which stale reports. Only the plan dirtyTree ignores is written, so following it never dirties the tree or opens a round.
func followPlan(top string, records []Finding) (notes []string, stale bool) {
	path, err := ignoredPlanPath(top)
	if err != nil || path == "" || resolvedInRepo(top, path) == "" {
		return nil, false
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
		reason := ""
		if f.Verdict != nil {
			reason = f.Verdict.Reason
		}
		proven = append(proven, plan.Proven{File: f.File, Test: planTestName(f), Status: status, Reason: reason})
	}
	// `plan settle` refuses to write a plan git ignores, so no command is suggested for one.
	hidden := ignored(top, path)
	written, left := plan.Follow(filepath.Join(top, filepath.FromSlash(path)), proven)
	if len(written) > 0 {
		notes = append(notes, "plan updated: "+path+" "+rowsByStatus(written))
	}
	for _, row := range left {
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
	return notes, len(left) > 0
}

// planTestName is the name a plan gives the finding's test: Go and pytest ids are recorded qualified by what the file
// already says, and plans name the function.
func planTestName(f Finding) string {
	if i := strings.LastIndex(f.Test, ".Test"); i >= 0 && strings.HasSuffix(f.File, "_test.go") {
		return f.Test[i+1:]
	}
	if path, name, ok := strings.Cut(f.Test, "::"); ok && strings.HasSuffix(path, ".py") {
		return name
	}
	return f.Test
}

// rowsByStatus reads as "F1, F2 fixed; F3 open", in the order the plan holds them.
func rowsByStatus(rows []plan.Unfollowed) string {
	var statuses []string
	ids := map[string][]string{}
	for _, row := range rows {
		if ids[row.Status] == nil {
			statuses = append(statuses, row.Status)
		}
		ids[row.Status] = append(ids[row.Status], row.ID)
	}
	for i, status := range statuses {
		statuses[i] = strings.Join(ids[status], ", ") + " " + status
	}
	return strings.Join(statuses, "; ")
}
