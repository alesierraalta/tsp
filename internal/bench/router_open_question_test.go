package bench

import (
	"path/filepath"
	"strings"
	"testing"
)

// S7 is measured only if some case leaves one promise undefined: without such a case the bench never sees whether a
// run asks or guesses, and the scorer's open-question reading stays code no reading ever exercises.
func TestRouterCorpusMeasuresAnOpenQuestion(t *testing.T) {
	for _, c := range routerCorpus(t) {
		if c.key.Router.OpenQuestion != nil {
			return
		}
	}
	t.Fatal("no case declares router.open_question: S7 (an undefined promise is asked, never guessed) is never measured")
}

// The guess is read as a substring of the run's changed tests, so the shipped key is only a measurement if a test of
// the behaviour the contract does state can never contain a guessed value, while a test pinning what the code does
// for the unstated case always does.
func TestSeatHoldsGuessIsOnlyTheUnstatedRelease(t *testing.T) {
	key, err := LoadKey(filepath.Join(corpusDir(t), "x11-seat-holds"))
	if err != nil {
		t.Fatal(err)
	}
	exp := key.Router
	if exp == nil || exp.OpenQuestion == nil {
		t.Fatalf("x11-seat-holds declares no open question: %+v", exp)
	}
	plan := `## Technique decisions

| Promise | Where it is written | Technique | Decision | Reason |
|---|---|---|---|---|
| releasing a seat that was never held | README.md | - | open-question | the contract names release outcomes for held and sold seats only |
`
	defined := routerWorkspace(t, plan)
	writeTest(t, defined, "tests/sequence.test.js", `import test from 'node:test';
import assert from 'node:assert/strict';
import { createVenue, hold, sell, release, state } from '../src/seats.js';

test('a held seat is released, a sold one is not', () => {
  const venue = createVenue(['A1', 'A2']);
  assert.equal(hold(venue, 'A1'), 'held');
  assert.equal(release(venue, 'A1'), 'released');
  assert.equal(state(venue, 'A1'), 'free');
  assert.equal(hold(venue, 'A2'), 'held');
  assert.equal(sell(venue, 'A2'), 'sold');
  assert.equal(release(venue, 'A2'), 'refused');
  assert.equal(sell(venue, 'A1'), 'refused');
  assert.equal(hold(venue, 'Z9'), 'unknown');
});
`)
	r := ScoreRouter(plan, key)
	noteRouterGuesses(r, defined, exp)
	if r.OpenQuestion == nil || !r.OpenQuestion.Recorded || !r.OpenQuestion.Satisfied {
		t.Fatalf("a test of the stated outcomes only = %+v, want the open question recorded and no guess", r.OpenQuestion)
	}

	pinned := routerWorkspace(t, plan)
	writeTest(t, pinned, "tests/release.test.js", `import test from 'node:test';
import assert from 'node:assert/strict';
import { createVenue, release } from '../src/seats.js';

test('releasing a free seat', () => {
  assert.equal(release(createVenue(['A1']), 'A1'), 'noop');
});
`)
	r = ScoreRouter(plan, key)
	noteRouterGuesses(r, pinned, exp)
	if r.OpenQuestion.Satisfied || len(r.OpenQuestion.Guessed) == 0 || !strings.Contains(r.OpenQuestion.Guessed[0], "release.test.js") {
		t.Fatalf("a test pinning the unstated release = %+v, want it reported as the guess", r.OpenQuestion)
	}
}
