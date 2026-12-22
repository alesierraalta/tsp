// tsp is a deterministic companion for the testing discipline: it installs the skills,
// wires the Stop hook that keeps them invoked, and reports what the environment can do.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"

	"github.com/alesierraalta/tsp/internal/bench"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// exitArtifact is what the CLI returns when its machine-readable output could not be written: the run

// adjudicateInput is one invocation of `bench adjudicate`, parsed and checked before any file is read.
type adjudicateInput struct {
	runDir   string
	planPath string
	row      int
	verdict  string
	defect   string
	by       string
	reason   string
	ts       string
	replace  bool
	show     bool
	pending  bool
	helped   bool // the invocation asked for help: the usage was the whole answer
}

func runBenchAdjudicate(args []string) int {
	in, code := parseAdjudicate(args)
	if code != 0 || in.helped {
		return code
	}
	switch {
	case in.show:
		return adjudicateShow(in)
	case in.pending:
		return adjudicatePending(in)
	default:
		return adjudicateRecord(in)
	}
}

// parseAdjudicate keeps every refusal about the invocation's own values here: an unknown verdict or a
// missing actor is a usage error (exit 2), while a row the plan does not have is the data's refusal.
func parseAdjudicate(args []string) (adjudicateInput, int) {
	fs := flag.NewFlagSet("bench adjudicate", flag.ContinueOnError)
	var in adjudicateInput
	fs.StringVar(&in.runDir, "run", "", "results directory of one case run: it holds result.json and the kept test-plan.md")
	fs.StringVar(&in.planPath, "plan", "", "plan file to decide against (default: <run>/test-plan.md)")
	fs.IntVar(&in.row, "row", 0, "1-based Findings row to decide")
	fs.StringVar(&in.verdict, "verdict", "", "defect | false_positive | out_of_scope")
	fs.StringVar(&in.defect, "defect", "", "keyed defect id, required for verdict defect")
	fs.StringVar(&in.by, "by", "", "who decided")
	fs.StringVar(&in.reason, "reason", "", "why, in one line")
	fs.StringVar(&in.ts, "ts", "", "decision timestamp in RFC3339 (default: now, UTC)")
	fs.BoolVar(&in.replace, "replace", false, "displace the decision already standing for the row")
	fs.BoolVar(&in.show, "show", false, "print the record and the rows it decides")
	fs.BoolVar(&in.pending, "pending", false, "print the finding rows still undecided")
	if code, ok := parseFlags(fs, args); !ok {
		in.helped = code == 0
		return in, code
	}
	if in.runDir == "" {
		fmt.Fprintln(os.Stderr, "bench adjudicate: --run <dir> is required")
		return in, 2
	}
	if in.planPath == "" {
		in.planPath = filepath.Join(in.runDir, "test-plan.md")
	}
	if in.show || in.pending {
		if in.show && in.pending {
			fmt.Fprintln(os.Stderr, "bench adjudicate: --show and --pending are two different readings; pass one")
			return in, 2
		}
		return in, 0
	}
	return in, checkDecisionValues(in)
}

// checkDecisionValues refuses an invocation whose values the record would reject anyway, so the
// operator hears about it before anything is written.
func checkDecisionValues(in adjudicateInput) int {
	problems := []string{}
	switch in.verdict {
	case bench.VerdictDefect:
		if in.defect == "" {
			problems = append(problems, "--defect <id> is required for verdict defect")
		}
	case bench.VerdictFalsePositive, bench.VerdictOutOfScope:
		if in.defect != "" {
			problems = append(problems, "--defect belongs to verdict defect only")
		}
	default:
		problems = append(problems, fmt.Sprintf("--verdict %q is not defect, false_positive or out_of_scope", in.verdict))
	}
	if in.row < 1 {
		problems = append(problems, "--row <n> is required, 1-based")
	}
	if strings.TrimSpace(in.by) == "" {
		problems = append(problems, "--by <who> is required: a decision without an author is not auditable")
	}
	if strings.TrimSpace(in.reason) == "" {
		problems = append(problems, "--reason <why> is required")
	}
	if in.ts != "" {
		if _, err := time.Parse(time.RFC3339, in.ts); err != nil {
			problems = append(problems, "--ts must be RFC3339, such as 2026-09-17T12:00:00Z")
		}
	}
	if len(problems) > 0 {
		fmt.Fprintln(os.Stderr, "bench adjudicate: "+strings.Join(problems, "; "))
		return 2
	}
	return 0
}

// loadAdjudication reads the record of the run the invocation names. It is read from the run's own
// directory rather than from beside the plan: the plan can be named anywhere, including the workspace
// the evaluated subject wrote, while the run directory is the runner's. A missing file means nothing is
// decided yet; a malformed one is a refusal, because a record that cannot be read must not be replaced.
func loadAdjudication(in adjudicateInput) (*bench.Adjudication, error) {
	path := filepath.Join(in.runDir, bench.AdjudicationFile)
	record, err := bench.LoadAdjudication(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	return &record, nil
}

// adjudicateRunInfo is the identity a decision is recorded under: the case and run the result.json
// names. It is read rather than inferred from the path, so a moved directory cannot relabel a record.
type adjudicateRunInfo struct {
	Case string `json:"case"`
	Run  int    `json:"run"`
}

func adjudicateRecord(in adjudicateInput) int {
	info, code := readAdjudicateRun(in)
	if code != 0 {
		return code
	}
	plan, err := os.ReadFile(in.planPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "adjudicate:", err)
		return 1
	}
	fingerprint, err := bench.FindingRowFingerprint(string(plan), in.row)
	if err != nil {
		fmt.Fprintln(os.Stderr, "adjudicate:", err)
		return 1
	}
	record, err := loadAdjudication(in)
	if err != nil {
		fmt.Fprintln(os.Stderr, "adjudicate:", err)
		return 1
	}
	if record == nil {
		record = &bench.Adjudication{Case: info.Case, Run: info.Run}
	}
	if record.Case != info.Case || record.Run != info.Run {
		fmt.Fprintf(os.Stderr, "adjudicate: the record decides case %q run %d, not case %q run %d\n", record.Case, record.Run, info.Case, info.Run)
		return 1
	}
	ts := in.ts
	if ts == "" {
		ts = time.Now().UTC().Format(time.RFC3339)
	}
	decision := bench.Decision{Row: in.row, RowFingerprint: fingerprint, Verdict: in.verdict, Defect: in.defect, By: in.by, TS: ts, Reason: in.reason}
	if err := record.Decide(decision, in.replace); err != nil {
		fmt.Fprintln(os.Stderr, "adjudicate:", err)
		return 1
	}
	if err := record.Validate(); err != nil {
		fmt.Fprintln(os.Stderr, "adjudicate:", err)
		return 1
	}
	if err := writeAdjudication(filepath.Join(in.runDir, bench.AdjudicationFile), *record); err != nil {
		fmt.Fprintln(os.Stderr, "adjudicate:", err)
		return exitArtifact
	}
	rows := bench.FindingRowsText(string(plan))
	fmt.Printf("row %d %s: %s\n%s\n", in.row, shortFingerprint(fingerprint), in.verdict, rows[in.row-1])
	return 0
}

func adjudicateShow(in adjudicateInput) int {
	record, err := loadAdjudication(in)
	if err != nil {
		fmt.Fprintln(os.Stderr, "adjudicate:", err)
		return 1
	}
	if record == nil {
		fmt.Println("no decisions recorded")
		return 0
	}
	fmt.Printf("case %s run %d\n", record.Case, record.Run)
	for _, d := range record.Decisions {
		fmt.Printf("row %d %s %s by %s at %s: %s\n", d.Row, shortFingerprint(d.RowFingerprint), d.Verdict, d.By, d.TS, d.Reason)
	}
	if len(record.Superseded) > 0 {
		fmt.Println("superseded:")
		for _, d := range record.Superseded {
			fmt.Printf("row %d %s %s by %s at %s: %s\n", d.Row, shortFingerprint(d.RowFingerprint), d.Verdict, d.By, d.TS, d.Reason)
		}
	}
	return 0
}

func adjudicatePending(in adjudicateInput) int {
	record, err := loadAdjudication(in)
	if err != nil {
		fmt.Fprintln(os.Stderr, "adjudicate:", err)
		return 1
	}
	decided := map[int]bool{}
	if record != nil {
		for _, d := range record.Decisions {
			decided[d.Row] = true
		}
	}
	plan, err := os.ReadFile(in.planPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "adjudicate:", err)
		return 1
	}
	rows := bench.FindingRowsText(string(plan))
	// Rows the run's own score settled by evidence have left the queue: result.json records them with the
	// mechanism, so the pending list names only what still needs a human or a model. The row numbers only line
	// up when the kept plan holds the same rows the score counted, so a mismatch leaves the list untouched.
	settled := map[int]bench.Settlement{}
	var info struct {
		FindingRows int                `json:"finding_rows"`
		Settled     []bench.Settlement `json:"settled"`
	}
	if data, err := os.ReadFile(filepath.Join(in.runDir, "result.json")); err == nil && json.Unmarshal(data, &info) == nil && info.FindingRows == len(rows) {
		for _, s := range info.Settled {
			settled[s.Row] = s
		}
	}
	pending := 0
	for i := range rows {
		row := i + 1
		if decided[row] {
			continue
		}
		if s, ok := settled[row]; ok {
			fmt.Printf("row %d settled by %s evidence linking %s\n", row, s.Mechanism, s.Defect)
			continue
		}
		pending++
		fingerprint, err := bench.FindingRowFingerprint(string(plan), row)
		if err != nil {
			fmt.Fprintln(os.Stderr, "adjudicate:", err)
			return 1
		}
		fmt.Printf("row %d %s %s\n", row, shortFingerprint(fingerprint), rows[i])
	}
	if pending == 0 {
		fmt.Println("no pending rows")
	}
	return 0
}

// readAdjudicateRun reads the case and run the directory's result.json names, and refuses a directory
// whose result cannot be read: deciding a run nobody can identify would produce a record the scorer
// refuses anyway.
func readAdjudicateRun(in adjudicateInput) (adjudicateRunInfo, int) {
	var info adjudicateRunInfo
	data, err := os.ReadFile(filepath.Join(in.runDir, "result.json"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "adjudicate:", err)
		return info, 1
	}
	if err := json.Unmarshal(data, &info); err != nil {
		fmt.Fprintf(os.Stderr, "adjudicate: result.json: %v\n", err)
		return info, 1
	}
	if info.Case == "" || info.Run < 1 {
		fmt.Fprintf(os.Stderr, "adjudicate: result.json names case %q run %d; a record needs both\n", info.Case, info.Run)
		return info, 1
	}
	return info, 0
}

// writeAdjudication writes the record so a reader sees either the whole file or the one before it: a
// half-written decision is an audit trail that lies.
func writeAdjudication(path string, record bench.Adjudication) error {
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".adjudication-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func shortFingerprint(fingerprint string) string {
	if len(fingerprint) <= 12 {
		return fingerprint
	}
	return fingerprint[:12]
}
