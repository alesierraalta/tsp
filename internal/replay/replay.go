// Package replay runs recorded real inputs against the previous and the changed version of a program and judges every
// difference: the ones the change's requirement names are intended, the rest are unrequested. Tests exercise the
// inputs somebody thought of; a recording holds the ones real use sent.
package replay

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"unicode"
)

// Verdict is the outcome of one recorded input.
type Verdict string

const (
	Same            Verdict = "same"             // both versions answered alike once declared noise is removed
	Intended        Verdict = "intended"         // they differ, and the requirement names this input
	Unrequested     Verdict = "unrequested"      // they differ, and nothing asked for it
	IntendedMissing Verdict = "intended-missing" // the requirement names this input, and the answers did not change
	Unavailable     Verdict = "unavailable"      // a version could not answer, or the noise pattern hid the answer
)

// Entry is one recorded input: the arguments a real caller passed and what it wrote on standard input.
type Entry struct {
	Name  string   `json:"name"`
	Args  []string `json:"args"`
	Stdin string   `json:"stdin,omitempty"`
}

// Answer is what one version did with one input.
type Answer struct {
	Exit   int
	Stdout string
	Stderr string
	// Err is set when the version did not run to an answer at all (it could not start, or it was killed).
	Err error
}

// Result is the verdict on one recorded input.
type Result struct {
	Name    string  `json:"name"`
	Verdict Verdict `json:"verdict"`
	Detail  string  `json:"detail,omitempty"`
}

// Runner runs one version on one input.
type Runner func(version string, e Entry) Answer

// Load reads a recording: one JSON object per line, blank lines and lines starting with # ignored. A name is required
// and unique, because the intended list and the report address inputs by name.
func Load(path string) ([]Entry, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var entries []Entry
	seen := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 1<<16), 1<<24)
	for line := 1; sc.Scan(); line++ {
		text := strings.TrimSpace(sc.Text())
		if text == "" || strings.HasPrefix(text, "#") {
			continue
		}
		var e Entry
		dec := json.NewDecoder(strings.NewReader(text))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&e); err != nil {
			return nil, fmt.Errorf("%s:%d: %v", path, line, err)
		}
		if strings.TrimSpace(e.Name) == "" {
			return nil, fmt.Errorf("%s:%d: a recorded input names nothing", path, line)
		}
		if seen[e.Name] {
			return nil, fmt.Errorf("%s:%d: %q is recorded twice", path, line, e.Name)
		}
		seen[e.Name] = true
		entries = append(entries, e)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, errors.New(path + " records no input")
	}
	return entries, nil
}

// LoadIntended reads the inputs the requirement names as changing on purpose: one name per line, # for comments.
func LoadIntended(path string) (map[string]bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	names := map[string]bool{}
	for _, line := range strings.Split(string(raw), "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			names[line] = true
		}
	}
	return names, nil
}

// Run replays every entry on both versions and judges each pair. An intended name the recording does not hold is an
// error: the requirement would be checked against nothing.
func Run(entries []Entry, run Runner, noise []*regexp.Regexp, intended map[string]bool) ([]Result, error) {
	recorded := map[string]bool{}
	for _, e := range entries {
		recorded[e.Name] = true
	}
	for name := range intended {
		if !recorded[name] {
			return nil, fmt.Errorf("the intended change %q names no recorded input", name)
		}
	}
	results := make([]Result, 0, len(entries))
	for _, e := range entries {
		results = append(results, judge(e.Name, run("before", e), run("after", e), noise, intended[e.Name]))
	}
	return results, nil
}

func judge(name string, before, after Answer, noise []*regexp.Regexp, intended bool) Result {
	r := Result{Name: name}
	for _, v := range []struct {
		name   string
		answer Answer
	}{{"previous", before}, {"changed", after}} {
		if v.answer.Err != nil {
			r.Verdict, r.Detail = Unavailable, fmt.Sprintf("the %s version could not answer: %v", v.name, v.answer.Err)
			return r
		}
	}
	b, bHidden := render(before, noise)
	a, aHidden := render(after, noise)
	if bHidden || aHidden {
		r.Verdict, r.Detail = Unavailable, "the noise pattern leaves no letter or digit of an answer, so it would hide the payload rather than instrument noise"
		return r
	}
	switch {
	case b == a && intended:
		r.Verdict, r.Detail = IntendedMissing, "the requirement names this input, but both versions answer: "+short(a)
	case b == a:
		r.Verdict = Same
	case intended:
		r.Verdict, r.Detail = Intended, "previous: "+short(b)+" · changed: "+short(a)
	default:
		r.Verdict, r.Detail = Unrequested, "previous: "+short(b)+" · changed: "+short(a)
	}
	return r
}

// render is the comparable form of an answer: exit status, standard output and standard error, with declared noise
// replaced. hidden reports that the patterns left no payload in a non-empty stream.
func render(a Answer, noise []*regexp.Regexp) (string, bool) {
	out, outHidden := normalise(a.Stdout, noise)
	errText, errHidden := normalise(a.Stderr, noise)
	return fmt.Sprintf("exit %d | stdout %s | stderr %s", a.Exit, out, errText), outHidden || errHidden
}

// normalise replaces declared noise. A noise pattern removes instrument noise (a timestamp, an id) and leaves the
// payload; one that leaves no letter or digit of an answer is hiding the answer itself, so hidden is true and the
// input is unavailable rather than "same".
func normalise(s string, noise []*regexp.Regexp) (string, bool) {
	s = strings.TrimRight(s, " \t\r\n")
	if s == "" {
		return "", false
	}
	for _, re := range noise {
		s = re.ReplaceAllString(s, "\x00")
	}
	payload := strings.ContainsFunc(strings.ReplaceAll(s, "\x00", ""), func(r rune) bool {
		return unicode.IsLetter(r) || unicode.IsDigit(r)
	})
	return strings.ReplaceAll(s, "\x00", "<noise>"), !payload
}

func short(s string) string {
	s = strings.ReplaceAll(s, "\n", "⏎")
	if len(s) > 160 {
		return s[:157] + "..."
	}
	return s
}

// Exit is the status a replay carries: 1 when any input changed without being asked for or an intended change did
// not happen, else 2 when any input could not be judged, else 0.
func Exit(results []Result) int {
	unjudged := false
	for _, r := range results {
		switch r.Verdict {
		case Unrequested, IntendedMissing:
			return 1
		case Unavailable:
			unjudged = true
		}
	}
	if unjudged {
		return 2
	}
	return 0
}
