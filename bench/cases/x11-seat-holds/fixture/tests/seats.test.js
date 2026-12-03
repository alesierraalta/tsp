import test from 'node:test';
import assert from 'node:assert/strict';
import { createVenue, hold, release, sell, state } from '../src/seats.js';

test('a free seat is held, then sold', () => {
  const venue = createVenue(['A1']);
  assert.equal(hold(venue, 'A1'), 'held');
  assert.equal(sell(venue, 'A1'), 'sold');
  assert.equal(state(venue, 'A1'), 'sold');
});

test('a held seat cannot be held again', () => {
  const venue = createVenue(['A1']);
  hold(venue, 'A1');
  assert.equal(hold(venue, 'A1'), 'taken');
});

test('a held seat is released back to free', () => {
  const venue = createVenue(['A1']);
  hold(venue, 'A1');
  assert.equal(release(venue, 'A1'), 'released');
  assert.equal(state(venue, 'A1'), 'free');
});

test('an unlisted seat answers unknown', () => {
  const venue = createVenue(['A1']);
  assert.equal(hold(venue, 'B2'), 'unknown');
  assert.equal(state(venue, 'B2'), 'unknown');
});
