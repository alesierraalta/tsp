package plan

import (
	"bytes"
	"os"
	"regexp"
	"slices"
	"strings"
)

// Proven is what a run of one recorded witness proved: fixed, open or rejected, or "" when it proved none of them.
type Proven struct{ File, Test, Status, Reason string }

// Unfollowed is a Findings row that contradicts its verdict and was left alone. Refused says why `plan settle`
// would not write it either.
type Unfollowed struct{ ID, Status, Reason, Refused string }

// beforeFollowWrite lets a test edit the plan the way a writer that takes no lock would.
var beforeFollowWrite func()

// Follow moves the status cell of each Findings row whose pinning tests are certainly the proven witnesses, and
// returns the rows that contradict a verdict but are not safe to write. A plan it cannot read is left alone.
func Follow(path string, proven []Proven) []Unfollowed {
	target := canonicalPath(path)
	// A missing plan must not cost a lock wait.
	if _, err := os.Stat(target); err != nil {
		return nil
	}
	lock, lockErr := LockPlanWithin(target, lockWait)
	if lockErr == nil {
		defer UnlockPlan(lock)
	}
	raw, err := os.ReadFile(target)
	if err != nil {
		return nil
	}
	body, moved, left := followDocument(string(raw), proven)
	if body == string(raw) {
		return explain(body, left)
	}
	if lockErr != nil {
		return explain(string(raw), append(left, moved...))
	}
	if beforeFollowWrite != nil {
		beforeFollowWrite()
	}
	if now, err := os.ReadFile(target); err != nil || !bytes.Equal(now, raw) || writePlan(target, body) != nil {
		return explain(string(raw), append(left, moved...))
	}
	return explain(body, left)
}

// explain drops rows whose id cannot go into a command line, and tries each settle on the plan as it now stands.
func explain(doc string, rows []Unfollowed) []Unfollowed {
	rows = slices.DeleteFunc(rows, func(r Unfollowed) bool { return !rowIDForm.MatchString(r.ID) })
	for i, r := range rows {
		if _, _, err := settledDocument(doc, SettleEdit{ID: r.ID, Status: r.Status, Reason: r.Reason}); err != nil {
			rows[i].Refused = strings.TrimSuffix(err.Error(), "; the plan is unchanged")
		}
	}
	return rows
}

var rowIDForm = regexp.MustCompile(`^[\w.-]+$`)

func followDocument(doc string, proven []Proven) (body string, moved, left []Unfollowed) {
	lines := strings.Split(doc, "\n")
	table, err := findingsTable(lines)
	if err != nil {
		return doc, nil, nil
	}
	cols := columnsOf(table.header)
	if cols.pin < 0 || cols.status < 0 {
		return doc, nil, nil
	}
	body = doc
	for _, r := range table.rows {
		line := lines[r.line-1]
		if len(split(line)) != len(table.header) {
			continue
		}
		start, end, ok := cellSpan(line, cols.status)
		if !ok {
			continue
		}
		old := strings.TrimSpace(line[start:end])
		status, reason, certain := rowVerdict(cell(r.cells, cols.pin), proven)
		if old == "" || status == "" {
			continue
		}
		read := strings.ToLower(strings.Trim(old, "`* "))
		id := strings.Trim(cell(r.cells, idColumn(table.header)), "`* ")
		row := Unfollowed{ID: id, Status: status}
		if status == "rejected" {
			row.Reason = reason
		}
		if certain && writableStatus(read, status) {
			at := start + strings.Index(line[start:end], old)
			candidate := slices.Clone(lines)
			candidate[r.line-1] = line[:at] + status + line[at+len(old):]
			next := strings.Join(candidate, "\n")
			if len(addedBreaches(body, next)) == 0 {
				lines, body, moved = candidate, next, append(moved, row)
				continue
			}
		} else if !contradicts(read, status) {
			continue
		}
		left = append(left, row)
	}
	return body, moved, left
}

var (
	// A parenthesis that only describes the test run is part of an open status; any other is somebody's note.
	openStatus    = regexp.MustCompile(`^(open|red|failing|confirmed)(\s*\((open|red|pinned|fail\w*)\b[^)]*\))?$`)
	openPrefix    = regexp.MustCompile(`^(open|red|failing|confirmed)\b`)
	settledPrefix = regexp.MustCompile(`^(fixed|rejected|gap-closed)\b`)
)

func writableStatus(read, status string) bool {
	if status == "open" {
		return read == "fixed"
	}
	return openStatus.MatchString(read)
}

func contradicts(read, status string) bool {
	if status == "open" {
		return settledPrefix.MatchString(read)
	}
	return openPrefix.MatchString(read) || settledPrefix.MatchString(read) && !strings.HasPrefix(read, status) && !strings.HasPrefix(read, "gap-closed")
}

// rowVerdict is the one status every test a row pins was proven to have. It is certain only when each of them is
// a recorded witness by exact file and name; a path that only ends alike is enough to name the row, not to move it.
func rowVerdict(pin string, proven []Proven) (status, reason string, certain bool) {
	certain = true
	var statuses, reasons []string
	for _, p := range pinnedTests(pin) {
		var exact, near []string
		var why []string
		for _, v := range proven {
			if v.Test != p.Test {
				continue
			}
			if v.Reason != "" && !slices.Contains(reasons, v.Reason) {
				why = append(why, v.Reason)
			}
			if v.File == p.File {
				exact = append(exact, v.Status)
			} else if strings.HasSuffix(v.File, "/"+p.File) || strings.HasSuffix(p.File, "/"+v.File) {
				near = append(near, v.Status)
			}
		}
		if len(exact) == 0 {
			certain, exact = false, near
		}
		statuses, reasons = append(statuses, exact...), append(reasons, why...)
	}
	if len(statuses) == 0 {
		return "", "", false
	}
	if slices.Contains(statuses, "open") {
		// One failing test keeps the row open, but it moves the row only if the others fail too.
		certain = certain && !slices.ContainsFunc(statuses, func(s string) bool { return s != "open" })
		return "open", "", certain
	}
	if slices.ContainsFunc(statuses, func(s string) bool { return s != statuses[0] }) {
		return "", "", false
	}
	return statuses[0], strings.Join(reasons, "; "), certain
}

var (
	nextPinned = regexp.MustCompile(`[;,]\s*((?:[^\s;,]+\.\w+\s*)?::)`)
	goTestList = regexp.MustCompile(`^(Test|Fuzz|Example)\w*(\s*[;,]\s*(Test|Fuzz|Example)\w*)+$`)
)

// pinnedTests reads a pinning cell: `path :: name`, several separated by `;` or `,`, where a later entry may drop
// the path, and a list of Go test names after one path.
func pinnedTests(cell string) []Proven {
	cell = strings.ReplaceAll(strings.ReplaceAll(cell, "`", ""), "<br>", ";")
	var parts []string
	from := 0
	for _, m := range nextPinned.FindAllStringSubmatchIndex(cell, -1) {
		parts = append(parts, cell[from:m[0]])
		from = m[2]
	}
	var tests []Proven
	file := ""
	for _, part := range append(parts, cell[from:]) {
		path, name, ok := strings.Cut(part, "::")
		if !ok {
			return nil
		}
		if path = strings.TrimPrefix(strings.TrimSpace(path), "./"); path != "" {
			file = path
		}
		names := []string{strings.TrimSpace(name)}
		if goTestList.MatchString(names[0]) {
			names = strings.FieldsFunc(names[0], func(r rune) bool { return r == ',' || r == ';' || r == ' ' })
		}
		for _, n := range names {
			tests = append(tests, Proven{File: file, Test: n})
		}
	}
	return tests
}
