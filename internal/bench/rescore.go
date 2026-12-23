package bench

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Rescore applies the current scoring and catch rules to a finished run: each case is re-read
// from the plan kept beside its result.json and, when the workspace was kept, its tests are
// re-checked. Cost, turns, and failure state come from the original run. The result is written
// under <results>/rescored so the original aggregate is never rewritten.
// lookup maps a case name to its case directory (fixture/, fix/, KEY.json).
func Rescore(results string, lookup func(caseName string) (string, error), suiteTimeout time.Duration) (Aggregate, error) {
	orig, err := readAggregate(results)
	if err != nil {
		return orig, err
	}
	skillVersion := skillVersionOf(results)
	provenance := provenanceForRescore(orig, skillVersion)
	agg := Aggregate{TS: time.Now().UTC().Format(time.RFC3339), Out: filepath.Join(results, "rescored"), Model: provenance.Model,
		RescoredFrom: results, RunTS: orig.TS, SkillVersion: provenance.SkillVersion, Corpus: provenance.Corpus, Runs: provenance.Runs,
		Provenance: provenance}
	// A rescore keeps what the original run recorded: the machine was measured at its start and is
	// not re-measured now.
	agg.Machine = orig.Machine
	for _, old := range orig.Cases {
		res := old
		agg.CostUSD += old.CostUSD
		dir := filepath.Join(results, old.Case, fmt.Sprint(max(old.Run, 1)))
		if !res.Tokens.HasUsage() || !res.Profile.Recorded() {
			// The result predates token and profile recording: recover what the run's streams
			// reported from its kept transcripts. A missing or unreadable transcript leaves it
			// not recorded: recovery never invents a number.
			tokens, profile := recoverRunStream(dir, effectiveRunner(orig.Provenance.Runner))
			if !res.Tokens.HasUsage() {
				res.Tokens = tokens
			}
			if !res.Profile.Recorded() {
				res.Profile = profile
			}
		}
		if old.Invalid || old.Failed {
			agg.Cases = append(agg.Cases, res)
			continue
		}
		caseDir, err := lookup(old.Case)
		if err != nil {
			return agg, fmt.Errorf("%s: %w", old.Case, err)
		}
		key, err := LoadKey(caseDir)
		if err != nil {
			return agg, fmt.Errorf("%s: %w", old.Case, err)
		}
		adj, err := runAdjudication(dir, old)
		if err != nil {
			return agg, fmt.Errorf("%s: %w", old.Case, err)
		}
		ws := filepath.Join(dir, "ws")
		if st, err := os.Stat(ws); err == nil && st.IsDir() {
			// The catch check runs before the scoring so the finding linkage can use its executable evidence.
			catch := Discriminate(caseDir, ws, key, suiteTimeout)
			scored, err := scoreWorkspaceLinked(ws, key, adj, catch)
			if err != nil {
				return agg, fmt.Errorf("%s: %w", old.Case, err)
			}
			res = merge(res, scored)
			res.Catch = catch
		} else {
			// No workspace to re-check: the run's own recorded catch result stands, and the finding linkage
			// uses it — a reading kept without caught_by simply has no executable evidence to link with.
			scored, err := scoreKeptPlanLinked(caseDir, dir, old, key, adj)
			if err != nil {
				return agg, fmt.Errorf("%s: %w", old.Case, err)
			}
			res = merge(res, scored)
			res.Catch = old.Catch // no workspace to re-check: the run's own verdict stands
		}
		res.Caught = res.Catch.Count()
		if res.FinalMessage == "" {
			res.FinalMessage = finalMessageFromLog(dir)
		}
		res.Misses = Diagnose(res, key)
		agg.Cases = append(agg.Cases, res)
	}
	finalizeAggregate(&agg)
	agg.Time = tallyTime(agg.Cases, 0, 0)
	if err := os.MkdirAll(agg.Out, 0o755); err != nil {
		return agg, err
	}
	if err := writeJSON(filepath.Join(agg.Out, "aggregate.json"), agg); err != nil {
		return agg, err
	}
	if err := os.WriteFile(filepath.Join(agg.Out, "summary.md"), []byte(Summary(agg)), 0o644); err != nil {
		return agg, err
	}
	return agg, nil
}

// scoreKeptPlanLinked scores the plan a run kept beside its result.json when no workspace was kept.
// The kept plan is the whole document the run delivered, and the case fixture may ship its own plan at
// the same path — a source-referenced case materializes the project's own docs/testing/test-plan.md —
// so scoring that document whole would credit the fixture's rows to the run. The run's own workspace
// scoring credits only the rows it added (planCredit), and the rescore must read the same way: when the
// fixture holds a plan at the path the run read (old.PlanPath, else the default), the score is restricted
// to the rows the kept plan added over it, through scoreAddedPlan, with the adjudication renumbered onto
// those rows. A fixture without a plan offers no baseline and the whole kept plan is scored as before; a
// baseline that exists but cannot be read credits nothing and says why, as planCredit does for a
// workspace with no baseline it can read.
func scoreKeptPlanLinked(caseDir, dir string, old Result, key Key, adj *Adjudication) (Result, error) {
	planPath := filepath.Join(dir, "test-plan.md")
	cur, err := os.ReadFile(planPath)
	if err != nil {
		// A kept plan that cannot be read is scored exactly as the plan-file reader scores it.
		return scorePlanFileWithAdjudication(planPath, key, adj, &old.Catch)
	}
	rel := old.PlanPath
	if rel == "" {
		rel = PlanPath
	}
	orig, origErr := os.ReadFile(filepath.Join(caseDir, FixtureDir, rel))
	switch {
	case origErr == nil:
		added, err := scoreAddedPlan(string(orig), string(cur), key, adj, &old.Catch)
		added.PlanFound = true
		return added, err
	case !errors.Is(origErr, os.ErrNotExist):
		r := Score("", key)
		r.PlanFound = true
		r.Notes = append(r.Notes, fmt.Sprintf("baseline plan %s could not be read (%v); no plan credit was counted", rel, origErr))
		return r, nil
	default:
		// A fixture without a plan keeps the reading the kept plan has on its own.
		return scorePlanWithAdjudication(string(cur), key, adj, &old.Catch)
	}
}

// runAdjudication reads the record kept in a run's directory and checks it decides this run.
// Applying one run's decisions to another run of the same case is the misattribution the record
// exists to prevent, so the run number is checked rather than trusted. A malformed record is a
// refusal: a rescore that ignored it would silently re-open the decisions it holds.
func runAdjudication(dir string, old Result) (*Adjudication, error) {
	path := filepath.Join(dir, AdjudicationFile)
	adj, err := LoadAdjudication(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, nil
	case err != nil:
		return nil, fmt.Errorf("%s: %w", AdjudicationFile, err)
	}
	if run := max(old.Run, 1); adj.Run != run {
		return nil, fmt.Errorf("%s decides run %d of case %q, not run %d of case %q", AdjudicationFile, adj.Run, adj.Case, run, old.Case)
	}
	return &adj, nil
}

// skillVersionOf reads the skill version the history recorded for a results directory, so a
// rescore row stays attributed to the version that produced the run.
func skillVersionOf(results string) string {
	for _, dir := range []string{filepath.Dir(filepath.Dir(results)), "bench"} {
		data, err := os.ReadFile(filepath.Join(dir, "history.jsonl"))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			var e HistoryEntry
			if json.Unmarshal([]byte(line), &e) == nil && e.Out == results && e.Kind != KindRescore {
				return e.SkillVersion
			}
		}
	}
	return ""
}

// transcriptAttempt names the attempt of a kept transcript file, transcript-<n>.jsonl.gz.
var transcriptAttempt = regexp.MustCompile(`^transcript-(\d+)\.jsonl\.gz$`)

// recoverRunStream sums the usage and the stream profile a run's kept transcripts report, one
// attempt at a time with the parser of the runner that produced them, the way the run summed its
// attempts. A transcript the run never wrote (an attempt with an empty stream) contributes
// nothing, as it did at run time; a transcript that is present but cannot be read to the end — a
// bad gzip header, a stream cut mid-block — leaves the whole run not recorded: recovery never
// invents a partial number or profile.
func recoverRunStream(dir, runner string) (Tokens, StreamProfile) {
	var total Tokens
	var profile StreamProfile
	entries, err := os.ReadDir(dir)
	if err != nil {
		return total, profile
	}
	var attempts []int
	for _, e := range entries {
		if m := transcriptAttempt.FindStringSubmatch(e.Name()); m != nil {
			if n, err := strconv.Atoi(m[1]); err == nil {
				attempts = append(attempts, n)
			}
		}
	}
	sort.Ints(attempts)
	for _, n := range attempts {
		f, err := os.Open(filepath.Join(dir, fmt.Sprintf("transcript-%d.jsonl.gz", n)))
		if err != nil {
			return Tokens{}, StreamProfile{}
		}
		zr, err := gzip.NewReader(f)
		if err != nil {
			_ = f.Close()
			return Tokens{}, StreamProfile{}
		}
		data, err := io.ReadAll(zr)
		_ = zr.Close()
		_ = f.Close()
		if err != nil {
			return Tokens{}, StreamProfile{}
		}
		ar := parseRunnerStream(runner, bytes.NewReader(data))
		total.Add(ar.Tokens)
		profile.Merge(ar.Profile)
	}
	return total, profile
}

// parseRunnerStream reads a kept transcript with the parser of the runner that produced it. agy's
// stream reports no usage, so its parser leaves the tokens not recorded.
func parseRunnerStream(runner string, r io.Reader) AgentResult {
	switch runner {
	case RunnerPi:
		return parsePiStream(r, skillScope{})
	case RunnerCodex:
		return parseCodexStream(r, skillScope{})
	case RunnerAgy:
		return parseAgyStream(r, skillScope{})
	default: // RunnerClaude, and an unknown runner reads as the bench's original runner
		return parseStream(r, skillScope{})
	}
}
