// Package garak reads NVIDIA garak report.jsonl and optional hitlog.jsonl files and translates
// them into Security coverage rows and an observed Evidence ledger row for a TSP plan.
// tsp never executes garak and adds no Python or external Go module dependencies.
package garak

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/alesierraalta/tsp/internal/plan"
)

// SupportedMajor, SupportedMinor, and SupportedVersionRange declare the garak report schema
// versions accepted by this importer. Any 0.18.<patch> release (including PEP 440 pre/post/dev/local
// suffixes and an optional leading "v") is accepted; all other versions are rejected fail-closed.
const (
	SupportedMajor        = 0
	SupportedMinor        = 18
	SupportedVersionRange = "0.18.x"
)

var versionRe = regexp.MustCompile(`^v?([0-9]+)\.([0-9]+)\.([0-9]+)(?:(?:a|b|rc|\.?post|\.?dev)[0-9]+|\+[A-Za-z0-9.]+)?$`)

// IsSupportedVersion reports whether v falls within SupportedVersionRange (0.18.x).
func IsSupportedVersion(v string) bool {
	m := versionRe.FindStringSubmatch(v)
	if m == nil {
		return false
	}
	major, err1 := strconv.Atoi(m[1])
	minor, err2 := strconv.Atoi(m[2])
	return err1 == nil && err2 == nil && major == SupportedMajor && minor == SupportedMinor
}

// Report is the validated, aggregated summary of one garak report.jsonl and optional hitlog.jsonl.
type Report struct {
	ReportPath   string        `json:"report_path"`
	ReportSHA256 string        `json:"report_sha256"`
	HitlogPath   string        `json:"hitlog_path,omitempty"`
	HitlogSHA256 string        `json:"hitlog_sha256,omitempty"`
	GarakVersion string        `json:"garak_version"`
	RunID        string        `json:"run_id,omitempty"`
	StartTime    string        `json:"start_time,omitempty"`
	Probes       []ProbeResult `json:"probes"`
	TotalEvals   int           `json:"total_evals"`
	TotalFails   int           `json:"total_fails"`
	TotalHits    int           `json:"total_hits"`
}

// ProbeResult aggregates all eval entries and optional hitlog lines for one garak probe.
type ProbeResult struct {
	Probe          string `json:"probe"`
	FirstEvalLine  int    `json:"first_eval_line"`
	Passed         int    `json:"passed"`
	Fails          int    `json:"fails"`
	Nones          int    `json:"nones"`
	TotalEvaluated int    `json:"total_evaluated"`
	TotalProcessed int    `json:"total_processed"`
	Hits           int    `json:"hits"`
}

// ProposeOptions configures how ProposeImport renders file paths and preview row IDs.
type ProposeOptions struct {
	ReportShown    string
	HitlogShown    string
	NextEvidenceID int
	NextCoverageID int
}

// ProposedImport holds the Evidence ledger row and Security coverage rows derived from a Report.
type ProposedImport struct {
	Report   Report                  `json:"report"`
	Covered  int                     `json:"covered"`
	Owed     int                     `json:"owed"`
	Evidence plan.Evidence           `json:"evidence"`
	Coverage []plan.SecurityCoverage `json:"coverage"`
}

type reportLine struct {
	EntryType      string `json:"entry_type"`
	GarakVersion   string `json:"garak_version"`
	StartTime      string `json:"start_time"`
	Run            string `json:"run"`
	Probe          string `json:"probe"`
	Passed         *int   `json:"passed"`
	Fails          *int   `json:"fails"`
	Nones          *int   `json:"nones"`
	TotalEvaluated *int   `json:"total_evaluated"`
	TotalProcessed *int   `json:"total_processed"`
}

type hitlogLine struct {
	Probe string `json:"probe"`
}

// ParseFiles reads and validates a garak report.jsonl file and an optional hitlog.jsonl file.
// Validation fails closed with an exact error naming the file and 1-based line number.
func ParseFiles(reportPath, hitlogPath string) (Report, error) {
	rep, probeIndex, err := parseReportFile(reportPath)
	if err != nil {
		return Report{}, err
	}
	if strings.TrimSpace(hitlogPath) != "" {
		if err := parseHitlogFile(hitlogPath, reportPath, &rep, probeIndex); err != nil {
			return Report{}, err
		}
	}
	return rep, nil
}

func parseReportFile(path string) (Report, map[string]int, error) {
	f, err := os.Open(path)
	if err != nil {
		return Report{}, nil, fmt.Errorf("read garak report %s: %w", path, err)
	}
	defer f.Close()

	hash := sha256.New()
	reader := bufio.NewReaderSize(io.TeeReader(f, hash), 64*1024)

	rep := Report{ReportPath: path}
	probeIndex := map[string]int{}
	hasInit := false
	lineNum := 0

	for {
		raw, eof, err := readLine(reader)
		if err != nil {
			return Report{}, nil, fmt.Errorf("read garak report %s: %w", path, err)
		}
		if len(raw) == 0 && eof {
			break
		}
		lineNum++
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 {
			if eof {
				break
			}
			continue
		}
		if trimmed[0] != '{' {
			return Report{}, nil, fmt.Errorf("%s:%d: invalid JSON object", path, lineNum)
		}
		var rec reportLine
		if err := json.Unmarshal(trimmed, &rec); err != nil {
			return Report{}, nil, fmt.Errorf("%s:%d: invalid JSON: %w", path, lineNum, err)
		}
		entryType := strings.TrimSpace(rec.EntryType)
		if entryType == "" {
			return Report{}, nil, fmt.Errorf("%s:%d: missing \"entry_type\"", path, lineNum)
		}
		switch entryType {
		case "init":
			if strings.TrimSpace(rec.GarakVersion) == "" {
				return Report{}, nil, fmt.Errorf("%s:%d: \"init\" entry is missing \"garak_version\"", path, lineNum)
			}
			if !IsSupportedVersion(rec.GarakVersion) {
				return Report{}, nil, fmt.Errorf("%s:%d: unsupported garak_version %q (supported: %s)", path, lineNum, plan.Quote(rec.GarakVersion), SupportedVersionRange)
			}
			if !hasInit {
				hasInit = true
				rep.GarakVersion = rec.GarakVersion
				rep.RunID = rec.Run
				rep.StartTime = rec.StartTime
			}
		case "eval":
			probe := strings.TrimSpace(rec.Probe)
			if probe == "" {
				return Report{}, nil, fmt.Errorf("%s:%d: \"eval\" entry is missing \"probe\"", path, lineNum)
			}
			if plan.IsPlaceholder(probe) {
				return Report{}, nil, fmt.Errorf("%s:%d: \"eval\" entry has placeholder probe %q", path, lineNum, plan.Quote(probe))
			}
			if rec.Passed == nil || rec.Fails == nil {
				return Report{}, nil, fmt.Errorf("%s:%d: \"eval\" entry is missing \"passed\" or \"fails\"", path, lineNum)
			}
			passed, fails := *rec.Passed, *rec.Fails
			nones := 0
			if rec.Nones != nil {
				nones = *rec.Nones
			}
			evalTotal := passed + fails
			if rec.TotalEvaluated != nil {
				evalTotal = *rec.TotalEvaluated
			}
			procTotal := evalTotal + nones
			if rec.TotalProcessed != nil {
				procTotal = *rec.TotalProcessed
			}
			if passed < 0 || fails < 0 || nones < 0 || evalTotal < 0 || procTotal < 0 {
				return Report{}, nil, fmt.Errorf("%s:%d: \"eval\" entry has negative count", path, lineNum)
			}
			if fails > evalTotal {
				return Report{}, nil, fmt.Errorf("%s:%d: \"eval\" entry has fails (%d) exceeding total_evaluated (%d)", path, lineNum, fails, evalTotal)
			}
			idx, exists := probeIndex[probe]
			if !exists {
				idx = len(rep.Probes)
				probeIndex[probe] = idx
				rep.Probes = append(rep.Probes, ProbeResult{
					Probe:         probe,
					FirstEvalLine: lineNum,
				})
			}
			p := &rep.Probes[idx]
			p.Passed += passed
			p.Fails += fails
			p.Nones += nones
			p.TotalEvaluated += evalTotal
			p.TotalProcessed += procTotal
			rep.TotalEvals++
			rep.TotalFails += fails
		}
		if eof {
			break
		}
	}

	if !hasInit {
		return Report{}, nil, fmt.Errorf("%s:1: missing \"init\" entry", path)
	}
	if rep.TotalEvals == 0 {
		last := lineNum
		if last < 1 {
			last = 1
		}
		return Report{}, nil, fmt.Errorf("%s:%d: report has no \"eval\" entries", path, last)
	}

	rep.ReportSHA256 = hex.EncodeToString(hash.Sum(nil))
	return rep, probeIndex, nil
}

func parseHitlogFile(path, reportPath string, rep *Report, probeIndex map[string]int) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("read garak hitlog %s: %w", path, err)
	}
	defer f.Close()

	hash := sha256.New()
	reader := bufio.NewReaderSize(io.TeeReader(f, hash), 64*1024)
	lineNum := 0

	for {
		raw, eof, err := readLine(reader)
		if err != nil {
			return fmt.Errorf("read garak hitlog %s: %w", path, err)
		}
		if len(raw) == 0 && eof {
			break
		}
		lineNum++
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 {
			if eof {
				break
			}
			continue
		}
		if trimmed[0] != '{' {
			return fmt.Errorf("%s:%d: invalid JSON object", path, lineNum)
		}
		var rec hitlogLine
		if err := json.Unmarshal(trimmed, &rec); err != nil {
			return fmt.Errorf("%s:%d: invalid JSON: %w", path, lineNum, err)
		}
		probe := strings.TrimSpace(rec.Probe)
		if probe == "" {
			return fmt.Errorf("%s:%d: hitlog entry is missing \"probe\"", path, lineNum)
		}
		idx, ok := probeIndex[probe]
		if !ok {
			return fmt.Errorf("%s:%d: hitlog probe %q is absent from report %s", path, lineNum, plan.Quote(probe), reportPath)
		}
		rep.Probes[idx].Hits++
		rep.TotalHits++
		if eof {
			break
		}
	}

	rep.HitlogPath = path
	rep.HitlogSHA256 = hex.EncodeToString(hash.Sum(nil))
	return nil
}

func readLine(r *bufio.Reader) ([]byte, bool, error) {
	line, err := r.ReadBytes('\n')
	if err == io.EOF {
		return line, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	return line, false, nil
}

// ProposeImport converts a validated garak Report into one observed Evidence ledger row and one
// Security coverage row (kind "attack class") per probe. All text originating from garak files is
// sanitised through plan.Quote so hostile content cannot inject Markdown table rows, columns,
// ANSI escapes, or prompt instructions.
func ProposeImport(rep Report, opts ProposeOptions) ProposedImport {
	nextE := opts.NextEvidenceID
	if nextE < 1 {
		nextE = 1
	}
	nextC := opts.NextCoverageID
	if nextC < 1 {
		nextC = 1
	}
	reportShown := opts.ReportShown
	if strings.TrimSpace(reportShown) == "" {
		reportShown = rep.ReportPath
	}
	hitlogShown := opts.HitlogShown
	if strings.TrimSpace(hitlogShown) == "" {
		hitlogShown = rep.HitlogPath
	}

	safeReport := safePath(reportShown)
	safeHitlog := ""
	if rep.HitlogPath != "" {
		safeHitlog = safePath(hitlogShown)
	}
	ver := plan.Quote(rep.GarakVersion)
	evID := "E" + strconv.Itoa(nextE) + "-????"

	coverage := make([]plan.SecurityCoverage, 0, len(rep.Probes))
	covered, owed := 0, 0
	for i, p := range rep.Probes {
		disp := "covered"
		reason := fmt.Sprintf("garak %s: 0/%d fails, 0 hits — pass means \"not found by these probes\"", ver, p.TotalEvaluated)
		switch {
		case p.Fails > 0 || p.Hits > 0:
			disp = "blocked"
			reason = fmt.Sprintf("garak %s: %d/%d fails, %d %s", ver, p.Fails, p.TotalEvaluated, p.Hits, pluralHit(p.Hits))
			owed++
		case p.TotalEvaluated == 0:
			disp = "blocked"
			reason = fmt.Sprintf("garak %s: 0/0 fails (0 evaluated), 0 hits", ver)
			owed++
		default:
			covered++
		}
		coverage = append(coverage, plan.SecurityCoverage{
			ID:          "C" + strconv.Itoa(nextC+i) + "-????",
			Source:      formatSource(reportShown, p.FirstEvalLine),
			Kind:        "attack class",
			Subject:     plan.Quote(p.Probe),
			Disposition: disp,
			Reason:      reason,
			EvidenceID:  evID,
		})
	}

	executed := fmt.Sprintf("garak %s imported from %s", ver, safeReport)
	if strings.TrimSpace(rep.RunID) != "" {
		executed = fmt.Sprintf("garak %s run %s imported from %s", ver, plan.Quote(rep.RunID), safeReport)
	}
	inputs := fmt.Sprintf("report=%s sha256:%s", safeReport, rep.ReportSHA256)
	repro := fmt.Sprintf("tsp plan import-garak --report %s", safeReport)
	if rep.HitlogPath != "" {
		inputs += fmt.Sprintf("; hitlog=%s sha256:%s", safeHitlog, rep.HitlogSHA256)
		repro += fmt.Sprintf(" --hitlog %s", safeHitlog)
	}

	evidence := plan.Evidence{
		ID:           evID,
		Claim:        fmt.Sprintf("garak %s report imported (%d probe(s): %d covered, %d owed; pass means not found by these probes)", ver, len(rep.Probes), covered, owed),
		Executed:     executed,
		Inputs:       inputs,
		Observed:     fmt.Sprintf("sha256:%s; %d probe(s): %d covered, %d owed (%d fails, %d hits)", rep.ReportSHA256, len(rep.Probes), covered, owed, rep.TotalFails, rep.TotalHits),
		Control:      "pass means not found by these probes, never proof of safety",
		Reproduction: repro,
		Label:        "observado",
	}

	return ProposedImport{
		Report:   rep,
		Covered:  covered,
		Owed:     owed,
		Evidence: evidence,
		Coverage: coverage,
	}
}

func pluralHit(n int) string {
	if n == 1 {
		return "hit"
	}
	return "hits"
}

func safePath(p string) string {
	s := filepath.ToSlash(p)
	if len(s) > plan.MaxQuoted-16 {
		s = filepath.Base(s)
	}
	return plan.Quote(s)
}

func formatSource(reportShown string, line int) string {
	return fmt.Sprintf("%s:%d", safePath(reportShown), line)
}
