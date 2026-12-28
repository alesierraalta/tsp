package ci

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	// A test is named when it takes a fifth of what its job takes, and 10 s: a shorter one is not worth a change.
	slowShare   = 0.2
	slowSeconds = 10
	// slowTests is how many of them are named.
	slowTests = 3
	// A download as large as four fifths of the restored cache is the same content again.
	sameContent = 0.8
)

// JobLog is the log of one job of one run.
type JobLog struct {
	Run     int64
	Job     string
	Seconds float64
	Text    string
}

// LogFindings is what the logs of the job that decides the wait show, below the level of a step.
type LogFindings struct {
	Job  string `json:"job"`
	Logs int    `json:"logs"`
	// Timed says the latest log has a time for each test. Without it, no slow test means nothing.
	Timed     bool           `json:"tests_timed"`
	SlowTests []SlowTest     `json:"slow_tests"`
	Caches    []CacheProblem `json:"caches"`
}

// SlowTest is a test that takes a large part of its job. A log cannot say whether it works or only waits.
type SlowTest struct {
	Name    string  `json:"name"`
	Seconds float64 `json:"seconds"`
	Share   float64 `json:"share_of_job"`
	Run     int64   `json:"run"`
}

// The ways a cache saves nothing.
const (
	CacheNeverRestored    = "never_restored"
	CacheDownloadedAnyway = "downloaded_anyway"
)

// CacheProblem is a cache that saves nothing.
type CacheProblem struct {
	Kind   string `json:"kind"`
	Detail string `json:"detail"`
	Runs   int    `json:"runs"`
	Of     int    `json:"of"`
}

// ReadLogs judges the logs of one job, the latest run first.
func ReadLogs(logs []JobLog) *LogFindings {
	if len(logs) == 0 {
		return nil
	}
	latest := logs[0]
	f := &LogFindings{Job: latest.Job, Logs: len(logs), SlowTests: []SlowTest{}, Caches: caches(logs)}
	times := testTimes(latest.Text)
	f.Timed = len(times) > 0
	for _, t := range times {
		if t.Seconds >= slowSeconds && t.Seconds >= slowShare*latest.Seconds {
			t.Share, t.Run = t.Seconds/latest.Seconds, latest.Run
			f.SlowTests = append(f.SlowTests, t)
		}
	}
	slices.SortStableFunc(f.SlowTests, func(a, b SlowTest) int { return cmp.Compare(b.Seconds, a.Seconds) })
	f.SlowTests = f.SlowTests[:min(len(f.SlowTests), slowTests)]
	return f
}

// Nothing says that the logs were judged and show no problem.
func (f *LogFindings) Nothing() bool {
	return f != nil && f.Timed && len(f.SlowTests) == 0 && len(f.Caches) == 0
}

// The lines on which each runner prints how long a test took.
var testLines = []struct {
	line        *regexp.Regexp
	name, value int
	unit        float64
}{
	{regexp.MustCompile(`^\s*[✔✖] (.+) \(([\d.]+)ms\)$`), 1, 2, 0.001},           // node --test
	{regexp.MustCompile(`^--- (?:PASS|FAIL): (\S+) \(([\d.]+)s\)$`), 1, 2, 1},    // go test -v
	{regexp.MustCompile(`^([\d.]+)s (?:call|setup|teardown)\s+(\S+)$`), 2, 1, 1}, // pytest --durations
}

// node --test prints its other format, TAP, when it writes to a file: the name, and its time some lines below.
var (
	tapName = regexp.MustCompile(`^\s*(?:not )?ok \d+ - (.+)$`)
	tapTime = regexp.MustCompile(`^\s*duration_ms: ([\d.]+)$`)
)

func testTimes(text string) []SlowTest {
	var out []SlowTest
	var tap string
	for line := range strings.Lines(text) {
		line = plain(line)
		if m := tapName.FindStringSubmatch(line); m != nil {
			tap = m[1]
		} else if m := tapTime.FindStringSubmatch(line); m != nil && tap != "" {
			ms, _ := strconv.ParseFloat(m[1], 64)
			out, tap = append(out, SlowTest{Name: tap, Seconds: ms / 1000}), ""
		}
		for _, kind := range testLines {
			if m := kind.line.FindStringSubmatch(line); m != nil {
				seconds, _ := strconv.ParseFloat(m[kind.value], 64)
				out = append(out, SlowTest{Name: m[kind.name], Seconds: seconds * kind.unit})
			}
		}
	}
	return out
}

var (
	stamp  = regexp.MustCompile(`^\x{feff}?\d{4}-\d\d-\d\dT[\d:.]+Z `)
	colour = regexp.MustCompile(`\x1b\[[\d;]*m`)
)

// plain is a log line without the time GitHub puts before it and the colours the runner adds.
func plain(line string) string {
	return strings.TrimRight(colour.ReplaceAllString(stamp.ReplaceAllString(line, ""), ""), "\r\n ")
}

var (
	restored = regexp.MustCompile(`(?i)^cache restored (?:successfully|from key)`)
	missed   = regexp.MustCompile(`(?i)^(?:cache not found for input keys?: .+|\S+ cache is not found|(?:##\[warning\])?.*dependencies file is not found.*)$`)
	size     = regexp.MustCompile(`^Cache Size: .*\((\d+) B\)$`)
	fetched  = regexp.MustCompile(`^Fetched ([\d.,]+) ([kMG]?B) in `) // apt-get
)

func caches(logs []JobLog) []CacheProblem {
	out := []CacheProblem{}
	var misses, again int
	var why, twice string
	for _, l := range logs {
		c := readCache(l.Text)
		if c.miss != "" && !c.hit {
			misses++
			why = c.miss
		}
		if c.hit && c.bytes > 0 && c.fetched >= sameContent*c.bytes {
			again++
			twice = fmt.Sprintf("%.0f MB were restored and %.0f MB downloaded after it", c.bytes/1e6, c.fetched/1e6)
		}
	}
	// One miss is how every cache begins; a key that never matches misses in all of them.
	if misses == len(logs) && misses > 1 {
		out = append(out, CacheProblem{Kind: CacheNeverRestored, Detail: why, Runs: misses, Of: len(logs)})
	}
	if again > 0 {
		out = append(out, CacheProblem{Kind: CacheDownloadedAnyway, Detail: twice, Runs: again, Of: len(logs)})
	}
	return out
}

type cacheUse struct {
	hit            bool
	miss           string
	bytes, fetched float64
}

func readCache(text string) cacheUse {
	var c cacheUse
	for line := range strings.Lines(text) {
		line = plain(line)
		switch {
		case restored.MatchString(line):
			c.hit = true
		case missed.MatchString(line):
			c.miss = strings.TrimPrefix(line, "##[warning]")
		case size.MatchString(line):
			c.bytes, _ = strconv.ParseFloat(size.FindStringSubmatch(line)[1], 64)
		case c.hit && fetched.MatchString(line):
			m := fetched.FindStringSubmatch(line)
			n, _ := strconv.ParseFloat(strings.ReplaceAll(m[1], ",", ""), 64)
			c.fetched += n * map[string]float64{"B": 1, "kB": 1e3, "MB": 1e6, "GB": 1e9}[m[2]]
		}
	}
	return c
}
