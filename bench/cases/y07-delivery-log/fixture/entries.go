package deliverylog

import (
	"bufio"
	"io"
	"strings"
)

// Entry is one line of the log.
type Entry struct {
	Time, Event, Sender string
}

// Entries reads a log back.
func Entries(r io.Reader) ([]Entry, error) {
	var entries []Entry
	lines := bufio.NewScanner(r)
	lines.Buffer(nil, 4*MaxBody)
	for lines.Scan() {
		fields := strings.Split(lines.Text(), "\t")
		if len(fields) != 3 {
			continue
		}
		entries = append(entries, Entry{fields[0], fields[1], fields[2]})
	}
	return entries, lines.Err()
}

// CountByEvent counts the entries of each event.
func CountByEvent(entries []Entry) map[string]int {
	counts := map[string]int{}
	for _, entry := range entries {
		counts[entry.Event]++
	}
	return counts
}
