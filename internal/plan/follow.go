package plan

import (
	"bytes"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
)

// Proven is what a run of one recorded witness proved: fixed, open or rejected, or "" when it proved none of them.
type Proven struct{ File, Test, Status, Reason string }

// Unfollowed is a Findings row that contradicts its verdict and was left alone. Refused says why `plan settle`
// would not write it either.
type Unfollowed struct {
	ID, Status, Reason, Refused string
	ReadOnly                    bool
}

// beforeFollowWrite lets a test edit the plan the way a writer that takes no lock would.
var beforeFollowWrite func()

// Follow moves the status cell of each Findings row whose pinning tests are certainly the proven witnesses. It
// returns the rows it wrote, and the rows that contradict a verdict but are not safe to write. A plan it cannot
// read is left alone.
func Follow(path string, proven []Proven) (written, stale []Unfollowed) {
	target := canonicalPath(path)
	// A missing plan must not cost a lock wait.
	if _, err := os.Stat(target); err != nil {
		return nil, nil
	}
	lock, lockErr := LockPlanWithin(target, lockWait)
	if lockErr == nil {
		defer UnlockPlan(lock)
	}
	raw, err := os.ReadFile(target)
	if err != nil {
		return nil, nil
	}
	body, moved, left := followDocument(string(raw), proven)
	// The write replaces the file by rename, which would get past the permission its owner set.
	if file, err := os.OpenFile(target, os.O_WRONLY, 0); err != nil {
		rows := explain(string(raw), append(left, moved...))
		for i := range rows {
			rows[i].ReadOnly = true
		}
		return nil, rows
	} else {
		_ = file.Close()
	}
	if body == string(raw) {
		return nil, explain(body, left)
	}
	if lockErr != nil {
		return nil, explain(string(raw), append(left, moved...))
	}
	if beforeFollowWrite != nil {
		beforeFollowWrite()
	}
	if now, err := os.ReadFile(target); err != nil || !bytes.Equal(now, raw) || writePlan(target, body) != nil {
		return nil, explain(string(raw), append(left, moved...))
	}
	return slices.DeleteFunc(moved, unnamedRow), explain(body, left)
}

// explain drops rows whose id cannot go into a command line, and tries each settle on the plan as it now stands.
func explain(doc string, rows []Unfollowed) []Unfollowed {
	rows = slices.DeleteFunc(rows, unnamedRow)
	for i, r := range rows {
		if _, _, err := settledDocument(doc, SettleEdit{ID: r.ID, Status: r.Status, Reason: r.Reason}); err != nil {
			rows[i].Refused = strings.TrimSuffix(err.Error(), "; the plan is unchanged")
		}
	}
	return rows
}

var rowIDForm = regexp.MustCompile(`^[\w.-]+$`)

func unnamedRow(r Unfollowed) bool { return !rowIDForm.MatchString(r.ID) }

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
		read := strings.TrimSpace(strings.ToLower(emphasis.Replace(old)))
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

var emphasis = strings.NewReplacer("*", "", "_", "", "`", "")

// openStatuses are the whole cells agents write for a defect still open. Any other text is somebody's note.
var openStatuses = map[string]bool{
	"open": true, "red": true, "confirmed": true,
	"open (red)": true, "open (failing)": true, "open (pinned, failing)": true,
	"open (red on head)": true, "open (red on current code)": true,
	"red (open)": true, "red (pinned)": true, "failing (red)": true,
	"red (fails on current code)": true, "red (fails on today's code)": true,
}

var (
	openPrefix    = regexp.MustCompile(`^(open|red|failing|confirmed)\b`)
	settledPrefix = regexp.MustCompile(`^(fixed|rejected|gap-closed)\b`)
)

func writableStatus(read, status string) bool {
	if status == "open" {
		return read == "fixed"
	}
	return openStatuses[read]
}

func contradicts(read, status string) bool {
	if status == "open" {
		return settledPrefix.MatchString(read)
	}
	return openPrefix.MatchString(read) || settledPrefix.MatchString(read) && !strings.HasPrefix(read, status) && !strings.HasPrefix(read, "gap-closed")
}

// rowVerdict is the one status every test a row pins was proven to have. It is certain only when one reading of
// the cell names a recorded witness, by exact file and name, for every entry, and no reading names any other. A
// path that only ends alike is enough to name the row, not to move it.
func rowVerdict(pin string, proven []Proven) (status, reason string, certain bool) {
	var statuses, reasons []string
	note := func(v Proven) {
		statuses = append(statuses, v.Status)
		if v.Reason != "" && !slices.Contains(reasons, v.Reason) {
			reasons = append(reasons, v.Reason)
		}
	}
	named := map[[2]string]bool{}
	var complete []map[[2]string]bool
	for _, reading := range pinnedReadings(pin) {
		ids, whole := map[[2]string]bool{}, true
		for _, entry := range reading {
			var exact, near []Proven
			entryIDs := map[[2]string]bool{}
			for _, v := range proven {
				for _, p := range entry {
					// A Go parent passes only when all its subtests pass. When it fails, any of them may be why.
					if v.Test != p.Test && (v.Status != "fixed" || goParent(p) != v.Test) {
						continue
					}
					if v.File == p.File {
						exact = append(exact, v)
						entryIDs[[2]string{v.File, v.Test}] = true
					} else if strings.HasSuffix(v.File, "/"+p.File) || strings.HasSuffix(p.File, "/"+v.File) {
						near = append(near, v)
					}
				}
			}
			if len(exact) == 0 {
				exact = near
			}
			for _, v := range exact {
				note(v)
			}
			whole = whole && len(entryIDs) == 1
			maps.Copy(named, entryIDs)
			maps.Copy(ids, entryIDs)
		}
		if whole {
			complete = append(complete, ids)
		}
	}
	certain = len(complete) > 0
	for _, ids := range complete {
		certain = certain && maps.Equal(ids, named)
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
	nextPinned = regexp.MustCompile("(?:[;,]|<br>)\\s*((?:`?[^\\s;,`]+\\.\\w+`?\\s*)?`?::)")
	goTestList = regexp.MustCompile(`^(Test|Fuzz|Example)\w*(\s*([;,]|<br>)\s*(Test|Fuzz|Example)\w*)+$`)
	goTestName = regexp.MustCompile(`(Test|Fuzz|Example)\w*`)
)

// goSubtest reads `TestX/case`, `TestX / case` and `TestX (subtests a, b)`.
var goSubtest = regexp.MustCompile(`^((?:Test|Fuzz)\w*)(?:\s*/\s*\S|\s+\(\s*(?i:sub-?tests?)\b)`)

// goParent is the Go test a pinned name is a subtest of, or "" when it is none or names other tests too.
func goParent(p Proven) string {
	name := strings.ReplaceAll(p.Test, "`", "")
	m := goSubtest.FindStringSubmatch(name)
	if m == nil || !strings.HasSuffix(p.File, "_test.go") || otherGoTest.MatchString(name[len(m[1]):]) {
		return ""
	}
	return m[1]
}

var otherGoTest = regexp.MustCompile(`[;,\s](Test|Fuzz)[A-Z_]\w*`)

// forms are the ways to read a piece of a cell: as written, and without a pair of backticks wrapping all of it.
func forms(s string) []string {
	s = strings.TrimSpace(s)
	if len(s) > 1 && s[0] == '`' && s[len(s)-1] == '`' {
		return []string{s, strings.TrimSpace(s[1 : len(s)-1])}
	}
	return []string{s}
}

// pinnedReadings reads a pinning cell every way it can be read: `path :: name`, or several separated by `;`, `,`
// or `<br>`, where a later entry may drop the path, and a list of Go test names after one path. Each entry of a
// reading holds the spellings backtick formatting allows it.
func pinnedReadings(cell string) (readings [][][]Proven) {
	for _, text := range forms(cell) {
		var parts []string
		from := 0
		for _, m := range nextPinned.FindAllStringSubmatchIndex(text, -1) {
			parts = append(parts, text[from:m[0]])
			from = m[2]
		}
		readings = append(readings, readEntries(append(parts, text[from:])))
		if len(parts) > 0 {
			readings = append(readings, readEntries([]string{text}))
		}
	}
	return readings
}

func readEntries(parts []string) (entries [][]Proven) {
	var files []string
	for _, part := range parts {
		var entry []Proven
		var list []string
		var carried []string
		for _, form := range forms(part) {
			path, name, ok := strings.Cut(form, "::")
			if !ok {
				continue
			}
			paths := files
			if strings.TrimSpace(path) != "" {
				paths = nil
				for _, p := range forms(path) {
					paths = append(paths, strings.TrimPrefix(p, "./"))
				}
			}
			carried = paths
			for _, n := range forms(name) {
				// Go names hold no backtick, comma or space, so a list of them reads one way only.
				plain := strings.ReplaceAll(n, "`", "")
				goFile := slices.ContainsFunc(paths, func(p string) bool { return strings.HasSuffix(strings.Trim(p, "`"), ".go") })
				if goFile && goTestList.MatchString(plain) {
					list = goTestName.FindAllString(plain, -1)
				}
				for _, p := range paths {
					entry = append(entry, Proven{File: p, Test: n})
				}
			}
		}
		files = carried
		if list == nil {
			entries = append(entries, entry)
			continue
		}
		for _, test := range list {
			var one []Proven
			for _, p := range files {
				one = append(one, Proven{File: p, Test: test})
			}
			entries = append(entries, one)
		}
	}
	return entries
}
