// Package scan turns the findings a real scanner produced into TSP findings, and never invents one.
//
// The scanners stay external: this package owns the scope (the files the change touched), the
// normalized shape (tool, rule, file, line, level, message), the severity gate, and the refusal to
// report an empty result when nothing was actually scanned. Structured results arrive as SARIF, the
// format semgrep, gitleaks, trivy and CodeQL all emit, so a scanner needs no adapter to be useful.
package scan

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/alesierraalta/tsp/internal/gitdiff"
)

// ErrUnusable marks a scan that measured nothing: no engine installed, or an unreadable report. A
// clean scan and an empty one are different answers and only one of them means the code is clean.
var ErrUnusable = errors.New("scan unusable")

// Severity levels SARIF uses, in the order this package gates on.
var severityRank = map[string]int{"note": 1, "warning": 2, "error": 3}

// Finding is one scanner result, normalized.
type Finding struct {
	Tool    string `json:"tool"`
	Rule    string `json:"rule"`
	File    string `json:"file"`
	Line    int    `json:"line"`
	Level   string `json:"level"`
	Message string `json:"message"`
}

// Report is what one scan measured.
type Report struct {
	Engine   string        `json:"engine"`
	Scanned  []string      `json:"scanned,omitempty"`
	Findings []Finding     `json:"findings,omitempty"`
	Notes    []string      `json:"notes,omitempty"`
	Elapsed  time.Duration `json:"elapsed"`
}

// Blocking reports whether a finding reaches the named level, so a repository can gate on errors while
// still reading the notes. A level this package does not know blocks nothing: guessing that "critical"
// means "error" is how a gate quietly changes meaning, so the caller validates the word instead.
func (r Report) Blocking(level string) bool {
	threshold, known := severityRank[strings.ToLower(strings.TrimSpace(level))]
	if !known {
		return false
	}
	for _, finding := range r.Findings {
		if severityRank[finding.Level] >= threshold {
			return true
		}
	}
	return false
}

// Deps are the process boundaries, injected so the decision is testable without a repository.
type Deps struct {
	Git      func(dir string, args ...string) (string, error)
	LookPath func(name string) (string, error)
	Run      func(ctx context.Context, dir, name string, args ...string) (string, error)
}

// Options are one scan.
type Options struct {
	Cwd    string
	Base   string        // commit-ish the change is measured from; empty reads the working tree
	Sarif  string        // read this report instead of running an engine
	Level  string        // gate at this level, default error
	Budget time.Duration // wall clock for the engine
	Deps   Deps
}

// Run scans the change: the report the caller named, or the engine installed for this stack.
func Run(ctx context.Context, opts Options) (Report, error) {
	d := opts.Deps
	if d.Git == nil {
		d.Git = gitdiff.Default
	}
	if d.LookPath == nil {
		d.LookPath = exec.LookPath
	}
	if d.Run == nil {
		d.Run = runAt
	}

	if strings.TrimSpace(opts.Sarif) != "" {
		changed, err := changedAt(opts.Cwd, opts.Base, d)
		if err != nil {
			return Report{}, err
		}
		root, _ := gitdiff.Root(opts.Cwd, d.Git)
		return readSarifAt(opts.Sarif, root, changed)
	}

	root, err := gitdiff.Root(opts.Cwd, d.Git)
	if err != nil {
		return Report{}, fmt.Errorf("%w: not a git repository: nothing to scan", ErrUnusable)
	}
	changed, err := changedAt(root, opts.Base, d)
	if err != nil {
		return Report{}, err
	}
	if len(changed) == 0 {
		return Report{Engine: "gitleaks", Scanned: changed}, nil
	}

	gitleaksBin, gitleaksErr := d.LookPath("gitleaks")
	semgrepBin, semgrepErr := d.LookPath("semgrep")
	if gitleaksErr != nil && semgrepErr != nil {
		return Report{}, fmt.Errorf("%w: no scanner is installed, so nothing was scanned: install gitleaks (https://github.com/gitleaks/gitleaks) or semgrep (\"pipx install semgrep\"), or pass --sarif with a report another tool wrote", ErrUnusable)
	}

	work, err := os.MkdirTemp("", "tsp-scan-")
	if err != nil {
		return Report{}, fmt.Errorf("%w: %v", ErrUnusable, err)
	}
	defer os.RemoveAll(work)

	started := time.Now()
	out := Report{Scanned: changed}
	var ranEngines []string
	var failures []string

	if gitleaksErr != nil {
		out.Notes = append(out.Notes, "gitleaks is not installed, so secrets were not scanned: install it from https://github.com/gitleaks/gitleaks")
	} else {
		findings, fail := gitleaksFindings(ctx, root, gitleaksBin, changed, d, work)
		if fail != "" {
			failures = append(failures, fail)
			out.Notes = append(out.Notes, fail)
		} else {
			ranEngines = append(ranEngines, "gitleaks")
			out.Findings = append(out.Findings, findings...)
		}
	}

	// A secrets scan is one class of finding, not the whole scan: when semgrep is installed its rules are
	// another engine over the same change, and when it is absent the note says only secrets were read. A
	// missing engine that says nothing is how a clean report lies.
	if semgrepErr != nil {
		out.Notes = append(out.Notes, "semgrep is not installed, so only secrets were scanned: install it with \"pipx install semgrep\" to read rules too")
	} else {
		findings, fail := semgrepFindings(ctx, root, semgrepBin, changed, d, work)
		if fail != "" {
			failures = append(failures, fail)
			out.Notes = append(out.Notes, fail)
		} else {
			ranEngines = append(ranEngines, "semgrep")
			out.Findings = append(out.Findings, findings...)
		}
	}

	if len(ranEngines) == 0 {
		return Report{}, fmt.Errorf("%w: %s", ErrUnusable, strings.Join(failures, "; "))
	}
	out.Engine = strings.Join(ranEngines, "+")
	out.Elapsed = time.Since(started)
	sort.Slice(out.Findings, func(i, j int) bool {
		if out.Findings[i].File != out.Findings[j].File {
			return out.Findings[i].File < out.Findings[j].File
		}
		return out.Findings[i].Line < out.Findings[j].Line
	})
	return out, nil
}

func gitleaksFindings(ctx context.Context, root, binary string, changed []string, d Deps, work string) ([]Finding, string) {
	report := filepath.Join(work, "gitleaks.sarif")
	if _, err := d.Run(ctx, root, binary, "detect", "--no-git", "--redact", "--report-format", "sarif", "--report-path", report); err != nil {
		// gitleaks exits 1 when it finds a leak; that is a result, not a failure.
		if _, statErr := os.Stat(report); statErr != nil {
			return nil, "gitleaks could not scan: " + err.Error()
		}
	}
	rep, err := readSarifAt(report, root, changed)
	if err != nil {
		return nil, "gitleaks wrote a report this reader could not read: " + err.Error()
	}
	return rep.Findings, ""
}

// semgrepFindings runs semgrep over the changed files when it is installed, and reports why it could
// not when it fails: the note is the difference between "no rule fired" and "no rule ran".
func semgrepFindings(ctx context.Context, root, binary string, changed []string, d Deps, work string) ([]Finding, string) {
	out := filepath.Join(work, "semgrep.sarif")
	args := append([]string{"scan", "--config", "auto", "--sarif", "--output", out, "--quiet"}, changed...)
	if _, err := d.Run(ctx, root, binary, args...); err != nil {
		if _, statErr := os.Stat(out); statErr != nil {
			return nil, "semgrep could not scan the change: " + err.Error()
		}
	}
	rep, err := readSarifAt(out, root, changed)
	if err != nil {
		return nil, "semgrep wrote a report this reader could not read: " + err.Error()
	}
	return rep.Findings, ""
}

// ReadSarif normalizes a report: every result becomes a finding, and only the files in scope survive.
// A nil scope means the caller did not narrow the report, so everything it says counts; an empty
// non-nil scope means the change touched nothing, so nothing survives. The two are different answers
// and conflating them would report an untouched file as part of the change.
func ReadSarif(path string, scope []string) (Report, error) {
	return readSarifAt(path, "", scope)
}

func readSarifAt(path, root string, scope []string) (Report, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Report{}, fmt.Errorf("%w: %v", ErrUnusable, err)
	}
	var doc sarif
	if err := json.Unmarshal(data, &doc); err != nil {
		return Report{}, fmt.Errorf("%w: the report is not SARIF: %v", ErrUnusable, err)
	}
	if doc.Runs == nil {
		return Report{}, fmt.Errorf("%w: the report is not SARIF: missing runs array", ErrUnusable)
	}
	scoped := scope != nil
	report := Report{Scanned: scope}
	inScope := map[string]bool{}
	for _, p := range scope {
		inScope[filepath.ToSlash(strings.TrimSpace(p))] = true
	}
	for _, run := range *doc.Runs {
		tool := run.Tool.Driver.Name
		if report.Engine == "" {
			report.Engine = tool
		}
		for _, result := range run.Results {
			file, line := result.location()
			file = normalizePath(file, root)
			if scoped && !inScope[file] {
				continue
			}
			report.Findings = append(report.Findings, Finding{
				Tool:    tool,
				Rule:    result.RuleID,
				File:    file,
				Line:    line,
				Level:   resultLevel(result, run.Tool.Driver.Rules),
				Message: strings.TrimSpace(result.Message.Text),
			})
		}
	}
	return report, nil
}

// resultLevel reads SARIF severity from the result first, then the rule's defaultConfiguration
// (the way Semgrep emits errors), and defaults to warning only when neither specifies a level.
func resultLevel(result sarifResult, rules []sarifRule) string {
	if level := strings.ToLower(strings.TrimSpace(result.Level)); level != "" {
		return level
	}
	if result.RuleIndex != nil && *result.RuleIndex >= 0 && *result.RuleIndex < len(rules) {
		if level := strings.ToLower(strings.TrimSpace(rules[*result.RuleIndex].DefaultConfiguration.Level)); level != "" {
			return level
		}
	}
	if result.RuleID != "" {
		for _, rule := range rules {
			if rule.ID == result.RuleID {
				if level := strings.ToLower(strings.TrimSpace(rule.DefaultConfiguration.Level)); level != "" {
					return level
				}
				break
			}
		}
	}
	return "warning"
}

// sarif is the part of the format this package understands.
type sarif struct {
	Runs *[]sarifRun `json:"runs"`
}

type sarifRule struct {
	ID                   string `json:"id"`
	DefaultConfiguration struct {
		Level string `json:"level"`
	} `json:"defaultConfiguration"`
}

type sarifRun struct {
	Tool struct {
		Driver struct {
			Name  string      `json:"name"`
			Rules []sarifRule `json:"rules"`
		} `json:"driver"`
	} `json:"tool"`
	Results []sarifResult `json:"results"`
}

type sarifResult struct {
	RuleID    string `json:"ruleId"`
	RuleIndex *int   `json:"ruleIndex"`
	Level     string `json:"level"`
	Message   struct {
		Text string `json:"text"`
	} `json:"message"`
	Locations []struct {
		PhysicalLocation struct {
			ArtifactLocation struct {
				URI string `json:"uri"`
			} `json:"artifactLocation"`
			Region struct {
				StartLine int `json:"startLine"`
			} `json:"region"`
		} `json:"physicalLocation"`
	} `json:"locations"`
}

// location is the first physical location of a result: the file and line a person can open.
func (r sarifResult) location() (string, int) {
	if len(r.Locations) == 0 {
		return "", 0
	}
	physical := r.Locations[0].PhysicalLocation
	return physical.ArtifactLocation.URI, physical.Region.StartLine
}

// normalizePath turns a report's URI into a repository-relative path.
func normalizePath(uri, root string) string {
	uri = strings.TrimSpace(uri)
	uri = strings.TrimPrefix(uri, "file://")
	uri = filepath.ToSlash(uri)
	if filepath.IsAbs(uri) {
		if root != "" {
			if rel, err := filepath.Rel(root, uri); err == nil && !strings.HasPrefix(rel, "..") {
				return strings.TrimPrefix(filepath.ToSlash(rel), "./")
			}
		}
		if wd, err := os.Getwd(); err == nil {
			if rel, err := filepath.Rel(wd, uri); err == nil && !strings.HasPrefix(rel, "..") {
				return strings.TrimPrefix(filepath.ToSlash(rel), "./")
			}
		}
	}
	return strings.TrimPrefix(uri, "./")
}

// changedAt is the candidate's paths, read the one way every command reads them.
func changedAt(dir, base string, d Deps) ([]string, error) {
	paths, err := gitdiff.Changed(dir, base, d.Git)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnusable, err)
	}
	return paths, nil
}

func runAt(ctx context.Context, dir, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}
