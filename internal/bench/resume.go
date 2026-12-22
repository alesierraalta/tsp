package bench

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// manifestName is the file a reading writes at its start so a later --resume can verify what the
// reading measured before trusting any of its results.
const manifestName = "manifest.json"

// SessionRecord is one session of a reading — one pass of bench run over it. WallClock stays nil
// while the session is open and when it was interrupted before it could be closed, so a reading
// whose sessions were not all recorded never reports a wall clock: never the last session's alone.
type SessionRecord struct {
	WallClock *float64 `json:"wall_clock_seconds,omitempty"`
}

// Manifest is the provenance a reading records when it starts, beside its results. A resume
// compares it field by field with what the new run would measure and refuses a reading that no
// longer measures the same thing. The corpus digest is the case selection alone, so raising --runs
// does not change the measurement's identity; the run count is compared separately.
type Manifest struct {
	MetricsVersion int             `json:"metrics_version"`
	Model          string          `json:"model"`
	Runner         string          `json:"runner"`
	SkillVersion   string          `json:"skill_version"`
	SkillsDigest   string          `json:"skills_digest,omitempty"`
	Corpus         string          `json:"corpus"`
	Cases          int             `json:"cases"`
	Runs           int             `json:"runs"`
	Rounds         int             `json:"rounds,omitempty"`
	Sessions       int             `json:"sessions,omitempty"`
	FixLoop        bool            `json:"fix_loop,omitempty"`
	AgentConfig    string          `json:"agent_config"`
	HeadlessLoop   bool            `json:"headless_loop,omitempty"`
	Prompt         string          `json:"prompt,omitempty"`
	Task           string          `json:"task,omitempty"`
	SessionLog     []SessionRecord `json:"session_log,omitempty"`
}

// provenance rebuilds the Provenance shape the compare refusals read, so a resume reuses the very
// checks bench compare applies instead of re-deriving them.
func (m Manifest) provenance() Provenance {
	return Provenance{
		Model: m.Model, Runner: m.Runner, SkillVersion: m.SkillVersion, SkillsDigest: m.SkillsDigest,
		Rounds: m.Rounds, Sessions: m.Sessions, FixLoop: m.FixLoop, AgentConfig: m.AgentConfig,
		HeadlessLoop: m.HeadlessLoop, Runs: m.Runs, Prompt: m.Prompt,
	}
}

// manifestForRun records what this run would measure, in the same normalization the provenance uses.
func manifestForRun(opts Options, corpus []CorpusCase) Manifest {
	p := provenanceForRun(opts, SelectionDigest(corpus), len(corpus))
	return Manifest{
		MetricsVersion: MetricsVersion,
		Model:          p.Model,
		Runner:         p.Runner,
		SkillVersion:   p.SkillVersion,
		SkillsDigest:   p.SkillsDigest,
		Corpus:         p.Corpus,
		Cases:          p.Cases,
		Runs:           p.Runs,
		Rounds:         p.Rounds,
		Sessions:       p.Sessions,
		FixLoop:        p.FixLoop,
		AgentConfig:    p.AgentConfig,
		HeadlessLoop:   p.HeadlessLoop,
		Prompt:         p.Prompt,
		Task:           opts.Task,
	}
}

// writeManifest writes the manifest atomically: JSON to a temp file in the same directory, renamed
// over manifest.json, so an interrupted write never leaves a half-written manifest a resume would
// trust.
func writeManifest(out string, m Manifest) error {
	path := filepath.Join(out, manifestName)
	tmp := path + ".tmp"
	if err := writeJSON(tmp, m); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func readManifest(out string) (Manifest, error) {
	data, err := os.ReadFile(filepath.Join(out, manifestName))
	if err != nil {
		return Manifest{}, err
	}
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

// startManifest records the reading's provenance when it starts and opens this session's entry in
// the session log. A resume keeps the earlier sessions' entries so the reading's wall clock can be
// summed across sessions.
func startManifest(opts Options, corpus []CorpusCase, resuming bool) error {
	m := manifestForRun(opts, corpus)
	if resuming {
		if old, err := readManifest(opts.Resume); err == nil {
			m.SessionLog = old.SessionLog
		}
	}
	m.SessionLog = append(m.SessionLog, SessionRecord{})
	return writeManifest(opts.Out, m)
}

// recordSession closes this session's entry in the manifest's session log and returns the reading's
// total wall clock: the sum of every recorded session, or 0 when any session was never recorded (an
// interrupted session has no wall clock to add), so a resumed reading never reports the last
// session's wall clock alone.
func recordSession(out string, wallClock float64) float64 {
	m, err := readManifest(out)
	if err != nil || len(m.SessionLog) == 0 {
		return 0
	}
	m.SessionLog[len(m.SessionLog)-1].WallClock = &wallClock
	if err := writeManifest(out, m); err != nil {
		return 0
	}
	total := 0.0
	for _, s := range m.SessionLog {
		if s.WallClock == nil {
			return 0
		}
		total += *s.WallClock
	}
	return total
}

// checkResume refuses a resume whose reading cannot be verified or whose provenance no longer
// matches what this run would measure. It runs before anything is written and before any agent
// starts.
func checkResume(opts Options, corpus []CorpusCase) error {
	m, err := readManifest(opts.Resume)
	if err != nil {
		if hasResults(opts.Resume) {
			return fmt.Errorf("%s holds results but no readable %s; a reading without its provenance cannot be resumed safely", opts.Resume, manifestName)
		}
		return fmt.Errorf("no reading to resume at %s (no %s)", opts.Resume, manifestName)
	}
	if err := refuseResumeMismatch(m, opts, corpus); err != nil {
		return err
	}
	if m.MetricsVersion != MetricsVersion {
		fmt.Fprintf(opts.Log, "resume: the reading started at metrics version %d; runs scored by an older version run again\n", m.MetricsVersion)
	}
	return nil
}

// hasResults reports whether a directory holds any trace of a reading: an aggregate or a run's
// result.json at <case>/<run>/result.json.
func hasResults(dir string) bool {
	if _, err := os.Stat(filepath.Join(dir, "aggregate.json")); err == nil {
		return true
	}
	found := false
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "result.json" {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err == nil && len(strings.Split(rel, string(filepath.Separator))) == 3 {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found
}

// refuseResumeMismatch compares the reading's manifest with what this run would measure and names
// the field that changed. The provenance checks are the ones bench compare applies; the corpus
// digest covers the case selection, the skill content is compared apart from the version, the
// prompt options separately, and raising --runs is the one change allowed.
func refuseResumeMismatch(m Manifest, opts Options, corpus []CorpusCase) error {
	before := m.provenance()
	after := provenanceForRun(opts, SelectionDigest(corpus), len(corpus))
	checks := []func(Provenance, Provenance) error{
		refuseModel,
		refuseRunner,
		refuseRounds,
		refuseSessions,
		refuseFixLoop,
		refuseHeadlessLoop,
		refuseAgentConfig,
	}
	for _, check := range checks {
		if err := check(before, after); err != nil {
			return err
		}
	}
	// refuseSkillVersion's --skill-versions hint belongs to compare, not to a resume.
	if err := refuseProvenanceString("skill version", before.SkillVersion, after.SkillVersion); err != nil {
		return err
	}
	if before.SkillsDigest != after.SkillsDigest {
		return fmt.Errorf("different skill content: the reading ran with skills %s, this run would use %s", before.SkillsDigest, after.SkillsDigest)
	}
	if m.Corpus != after.Corpus {
		return fmt.Errorf("different corpus or case selection: the reading covers %s, this run asks for %s", m.Corpus, after.Corpus)
	}
	if err := refuseProvenanceString("prompt", before.Prompt, after.Prompt); err != nil {
		return err
	}
	if err := refuseProvenanceString("task", m.Task, opts.Task); err != nil {
		return err
	}
	// Raising --runs is allowed, because the staged comparison adds runs after a first look;
	// lowering it is refused, because the kept runs were taken under fewer runs per case.
	if opts.Runs < m.Runs {
		return fmt.Errorf("different runs per case: the reading has %d, the resume lowers to %d; raising --runs is allowed, lowering is refused", m.Runs, opts.Runs)
	}
	return nil
}

// scanKept reads the result each unit left in the reading directory and keeps the ones a resume may
// reuse: present, parseable, valid, belonging to this case and run number, and scored by the current
// metrics version. Anything else runs again. It returns the kept results and the superseded cost:
// the cost of a failed or invalid run that runs again has already been paid and is recorded in the
// aggregate as superseded_cost_usd, counted towards the cost ceiling but never added to the
// per-run cost metrics.
func scanKept(out string, units []unit, log io.Writer) (kept map[int]Result, supersededCost float64) {
	kept = map[int]Result{}
	for i, u := range units {
		if u.invalid {
			continue
		}
		name := filepath.Base(u.caseDir)
		data, err := os.ReadFile(filepath.Join(out, name, fmt.Sprint(u.run), "result.json"))
		if err != nil {
			continue // missing or unreadable: the unit runs again
		}
		var res Result
		if err := json.Unmarshal(data, &res); err != nil {
			fmt.Fprintf(log, "resume: %s #%d has a half-written result.json; running it again\n", name, u.run)
			continue
		}
		switch {
		case res.Failed || res.Invalid:
			state := "failed"
			if res.Invalid {
				state = "invalid"
			}
			fmt.Fprintf(log, "resume: %s #%d left a %s result (cost $%.3f); it runs again and that cost is superseded, not carried into the aggregate\n", name, u.run, state, res.CostUSD)
			supersededCost += res.CostUSD
		case res.Case != name || res.Run != u.run:
			fmt.Fprintf(log, "resume: %s #%d result.json belongs to another case or run; running it again\n", name, u.run)
		case res.MetricsVersion != MetricsVersion:
			fmt.Fprintf(log, "resume: %s #%d was scored by metrics version %d, the current is %d; running it again\n", name, u.run, res.MetricsVersion, MetricsVersion)
		default:
			kept[i] = res
		}
	}
	return kept, supersededCost
}
