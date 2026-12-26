package bench

import (
	"fmt"
	"path/filepath"
	"time"
)

// unitRun is what one case-run knows so far, carried from one step of runOnce to the next.
type unitRun struct {
	caseDir string
	ws      string
	key     Key
	opts    Options // what the bench was asked, with Keep forced on for a pin run
	runOpts Options // opts as the agent gets them: its own config copy and task
	res     Result

	started      time.Time   // when the first agent run began
	roundSeconds float64     // how long the last agent round took
	ar           AgentResult // the last agent answer that counts
	attempts     int         // where the next agent run numbers its logs from
}

// runOnce runs one case once. A step that returns true has ended the run with the result beside it.
func runOnce(caseDir string, key Key, run int, opts Options, queueWait float64) (res Result) {
	u := newUnitRun(caseDir, key, run, opts, queueWait)
	if out, done := u.scaffoldFixture(); done {
		return out
	}
	if u.opts.DryRun {
		return u.scoreDryRun()
	}
	if out, done := u.copyAgentConfig(); done {
		return out
	}
	if u.opts.Sessions > 1 {
		return runSessions(u.caseDir, u.ws, u.key, u.runOpts, u.opts, u.res)
	}
	if u.opts.PinFrom != "" {
		// The chain's whole instruction is the review's findings: the case's request and the bench prompt never
		// reach this arm, because the claim to pin was already made by the reviewer (S1, S2).
		u.runOpts.Task = PinPrompt(u.opts.PinFrom)
	}
	if out, done := u.runFirstRound(); done {
		return out
	}
	if out, done := u.askToRecordFindings(); done {
		return out
	}
	if out, done := u.escalateIfNothingPinned(); done {
		return out
	}
	if out, done := u.runRemainingRounds(); done {
		return out
	}
	u.res.Seconds = time.Since(u.started).Seconds()
	u.res.FinalMessage = clipFinalMessage(u.ar.Result)
	switch u.opts.Runner {
	case RunnerReview:
		return u.scoreReviewerAnswer()
	case RunnerGentleReview:
		return u.scoreReviewTranscript()
	}
	return u.catchAndScore()
}

// newUnitRun opens the result and its clock.
func newUnitRun(caseDir string, key Key, run int, opts Options, queueWait float64) *unitRun {
	unitStarted := phaseNow()
	name := filepath.Base(caseDir)
	ws := filepath.Join(opts.Out, name, fmt.Sprint(run), "ws")
	// `tsp findings` and the agents run inside the workspace, where a path relative to the bench's cwd is lost.
	if abs, err := filepath.Abs(ws); err == nil {
		ws = abs
	}
	if opts.PinFrom != "" {
		// The Pinning section the chain wrote is its whole measurement: a workspace thrown away takes the section
		// with it, so the arm keeps it whether or not the run landed perfectly.
		opts.Keep = true
	}
	res := Result{Case: name, Run: run, Family: key.Family, Total: len(key.Defects), Workspace: ws}
	// The unit's clock opens here: finish closes the total from it before writing result.json, and
	// the queue wait the scheduler measured before the unit started is recorded beside it.
	res.Phases.start = unitStarted
	res.Phases.addQueueWait(queueWait)
	return &unitRun{caseDir: caseDir, ws: ws, key: key, opts: opts, res: res}
}

// scaffoldFixture builds the workspace; a fixture that cannot be built or is not green makes the run invalid.
func (u *unitRun) scaffoldFixture() (Result, bool) {
	opts := u.opts
	scaffold := Scaffold
	if opts.AsChange {
		scaffold = func(caseDir, ws string, key Key, timeout time.Duration) (SuiteResult, error) {
			return ScaffoldAsChangeFrom(caseDir, ws, key, timeout, opts.EmptyBase)
		}
	}
	scaffoldStarted := phaseNow()
	suite, err := scaffold(u.caseDir, u.ws, u.key, opts.SuiteTimeout)
	u.res.Phases.addScaffold(phaseNow().Sub(scaffoldStarted).Seconds())
	u.res.Suite = suite
	if err != nil {
		u.res.Invalid, u.res.InvalidReason = true, err.Error()
		return finish(u.res, opts, true), true
	}
	if !suite.Green {
		u.res.Invalid, u.res.InvalidReason = true, fmt.Sprintf("fixture suite not green (exit %d)", suite.ExitCode)
		return finish(u.res, opts, true), true
	}
	return Result{}, false
}

func (u *unitRun) scoreDryRun() Result {
	u.res.Notes = append(u.res.Notes, "dry-run: agent not spawned")
	scoringStarted := phaseNow()
	scored := ScoreWorkspace(u.ws, u.key)
	u.res.Phases.addScoring(phaseNow().Sub(scoringStarted).Seconds())
	u.res = merge(u.res, scored)
	return finish(u.res, u.opts, false)
}

// copyAgentConfig sets runOpts. Every run works on its own copy of the prepared config: a worker pool runs
// several cases at once, and a shared config would let them see each other's login refreshes, caches, and home
// writes, which is exactly the state the throwaway config exists to keep out of a measurement.
func (u *unitRun) copyAgentConfig() (Result, bool) {
	u.runOpts = u.opts
	if u.opts.ConfigDir == "" {
		return Result{}, false
	}
	// The agent runs inside its workspace, so a path relative to the bench's own cwd (the usual
	// `--out bench/results/<run>`) would point at nothing from there.
	clone, err := filepath.Abs(filepath.Join(filepath.Dir(u.ws), agentConfigDir))
	if err == nil {
		err = cloneAgentConfig(u.opts.ConfigDir, clone, u.runOpts.ConfigMode)
	}
	if err != nil {
		u.res.Failed, u.res.FailReason = true, "agent config could not be copied: "+err.Error()
		return finish(u.res, u.opts, true), true
	}
	u.runOpts.ConfigDir = clone
	return Result{}, false
}

func (u *unitRun) runFirstRound() (Result, bool) {
	u.started = time.Now()
	u.ar, u.attempts = runAgent(u.ws, u.key, u.runOpts, u.opts, &u.res, 0)
	u.roundSeconds = time.Since(u.started).Seconds()
	if u.res.Failed {
		u.res.Seconds = time.Since(u.started).Seconds()
		// An agent that never ran is not a detection result; scoring it would read as recall 0.
		if u.opts.Rounds > 1 {
			recordFailedRound(&u.res, u.roundSeconds)
		}
		u.res.Notes = append(u.res.Notes, u.res.FailReason)
		return finish(u.res, u.opts, true), true
	}
	if u.res.Invalid {
		u.res.Seconds = time.Since(u.started).Seconds()
		return finish(u.res, u.opts, true), true
	}
	return Result{}, false
}

// askToRecordFindings spends one follow-up, when asked for, on a plan that holds no finding. It tells the run
// what the plan is missing and nothing else, in the same workspace: the same instruction the host gives at
// settle, moved into the runner so a measurement can see its effect.
func (u *unitRun) askToRecordFindings() (Result, bool) {
	if !u.opts.RecordNudge || u.res.Failed || !needsRecordNudge(u.ws) {
		return Result{}, false
	}
	notes := u.runOpts
	notes.Followup = RecordInstruction
	before := u.res.Turns
	u.res.RecordNudgeAsked = true
	ar, attempts := runAgent(u.ws, u.key, notes, u.opts, &u.res, u.attempts)
	if u.res.Failed {
		return Result{}, false
	}
	if u.res.Invalid {
		u.res.Seconds = time.Since(u.started).Seconds()
		return finish(u.res, u.opts, true), true
	}
	u.ar, u.attempts = ar, attempts
	u.res.RecordedAfterNudge = recordedAfterNudge(u.ws)
	u.res.Notes = append(u.res.Notes, fmt.Sprintf("record nudge: the plan held no finding after %d turn(s), so the run was asked once to record what it found", before))
	return Result{}, false
}

func (u *unitRun) escalateIfNothingPinned() (Result, bool) {
	if u.opts.EscalateModel == "" || pinsADefect(u.ws, u.opts.SuiteTimeout) {
		return Result{}, false
	}
	// The first run left no new test failing on the unmodified code, so it pinned nothing: the case runs again
	// from the fixture with the escalation model, and the run pays for both attempts.
	u.res.Notes = append(u.res.Notes, "no new test failed on the unmodified code: escalated to "+u.opts.EscalateModel)
	if err := rescaffold(u.caseDir, u.ws, u.key, u.runOpts.ConfigDir, u.opts); err != nil {
		u.res.Seconds = time.Since(u.started).Seconds()
		u.res.Failed, u.res.FailReason = true, "escalation could not reset the workspace: "+err.Error()
		u.res.Notes = append(u.res.Notes, u.res.FailReason)
		return finish(u.res, u.opts, true), true
	}
	escOpts := u.runOpts
	escOpts.Model = u.opts.EscalateModel
	u.res.Escalated = true
	u.ar, u.attempts = runAgent(u.ws, u.key, escOpts, u.opts, &u.res, u.attempts)
	if u.res.Failed || u.res.Invalid {
		u.res.Seconds = time.Since(u.started).Seconds()
		if u.res.Failed {
			u.res.Notes = append(u.res.Notes, u.res.FailReason)
		}
		return finish(u.res, u.opts, true), true
	}
	return Result{}, false
}

// runRemainingRounds runs rounds 2 and up. The round that just ended is recorded before the next one starts,
// so the next one can be told what it left failing on the unmodified code and work in the same workspace on
// what those tests do not cover.
func (u *unitRun) runRemainingRounds() (Result, bool) {
	for round := 2; round <= u.opts.Rounds; round++ {
		catchStarted := phaseNow()
		roundCatch := Discriminate(u.caseDir, u.ws, u.key, u.opts.SuiteTimeout)
		u.res.Phases.addCatchCheck(phaseNow().Sub(catchStarted).Seconds())
		witnesses := recordRound(&u.res, u.ws, roundCatch, u.roundSeconds, u.opts.SuiteTimeout)
		roundOpts := u.runOpts
		roundOpts.Followup = roundFollowup(witnesses)
		roundStarted := time.Now()
		u.ar, u.attempts = runAgent(u.ws, u.key, roundOpts, u.opts, &u.res, u.attempts)
		if u.res.Failed || u.res.Invalid {
			u.res.Seconds = time.Since(u.started).Seconds()
			if u.res.Invalid {
				return finish(u.res, u.opts, true), true
			}
			recordFailedRound(&u.res, time.Since(roundStarted).Seconds())
			u.res.Notes = append(u.res.Notes, fmt.Sprintf("round %d: %s", round, u.res.FailReason))
			return finish(u.res, u.opts, true), true
		}
		u.roundSeconds = time.Since(roundStarted).Seconds()
	}
	return Result{}, false
}

// scoreReviewerAnswer scores a reviewer, which writes no plan and no test: its answer is scored by the plan's
// matcher, and no catch runs.
func (u *unitRun) scoreReviewerAnswer() Result {
	if scored, err := ScoreReviewText(u.ar.Result, u.key); err != nil {
		u.res.Failed, u.res.FailReason = true, "the reviewer answered with no findings object: "+err.Error()
	} else {
		u.res = merge(u.res, scored)
	}
	u.res.Misses = Diagnose(u.res, u.key)
	return finish(u.res, u.opts, u.res.Detected < u.res.Total)
}

// scoreReviewTranscript scores a gentle review. A review writes no plan and no test: its findings are scored
// with the plan matcher, and no catch is run, because a test the arm never meant to write is not a miss of
// the review.
func (u *unitRun) scoreReviewTranscript() Result {
	u.res = merge(u.res, ScoreReview(u.ar.Transcript, u.key))
	u.res.Misses = Diagnose(u.res, u.key)
	return finish(u.res, u.opts, u.res.Detected < u.res.Total)
}

// catchAndScore measures what the agent left in the workspace and ends the run.
func (u *unitRun) catchAndScore() Result {
	// The catch check runs before the scoring so the scorer can link a finding row to a defect its pinning test
	// caught; it stages copies in a temp dir and never writes the workspace, so the order costs nothing.
	catchStarted := phaseNow()
	catch := Discriminate(u.caseDir, u.ws, u.key, u.opts.SuiteTimeout)
	u.res.Phases.addCatchCheck(phaseNow().Sub(catchStarted).Seconds())
	scoringStarted := phaseNow()
	scored, _ := scoreWorkspaceLinked(u.ws, u.key, nil, catch)
	u.res = merge(u.res, scored)
	u.res.Phases.addScoring(phaseNow().Sub(scoringStarted).Seconds())
	u.res.Catch = catch
	u.res.Caught = catch.Count()
	if u.opts.PinFrom != "" {
		u.res.PinChain = readPinChain(u.ws, u.key)
	}
	if u.opts.Rounds > 1 {
		recordRound(&u.res, u.ws, u.res.Catch, u.roundSeconds, u.opts.SuiteTimeout)
	}
	u.res.Misses = Diagnose(u.res, u.key)
	// The loop is measured after the run's own numbers are closed, so round 1 stays exactly what a one-pass run
	// would have recorded and the fix and both arms are counted apart (D1, D2).
	if u.opts.FixLoop {
		u.res.FixLoop = runFixLoop(u.caseDir, u.ws, u.key, u.runOpts, u.opts)
	}
	// Misses of either measure keep their workspace so they can be classified.
	return finish(u.res, u.opts, u.res.Recall < 1 || (u.res.Catch.Checked && u.res.Caught < u.res.Total))
}

// readPinChain reads what the chain pinned from the plan it wrote, beside the detection and never inside it
// (S4): the defects it pinned are listed in key order, so the count reads against a TSP arm's caught.
func readPinChain(ws string, key Key) *PinChainResult {
	chain, pinned := ScorePinning(ws), PinnedDefects(ws, key)
	for _, d := range key.Defects {
		if pinned[d.ID] {
			chain.Defects = append(chain.Defects, d.ID)
		}
	}
	return &chain
}
