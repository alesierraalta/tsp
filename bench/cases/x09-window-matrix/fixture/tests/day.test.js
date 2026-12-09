import test from 'node:test';
import assert from 'node:assert/strict';
import { localDay, reportHeader, windowLabel } from '../src/day.js';

const instant = new Date('2026-03-01T02:30:00Z');

test('the day is the calendar day of the configured zone', () => {
  assert.equal(localDay(instant, 'UTC'), '2026-03-01');
  assert.equal(localDay(instant, 'America/Santiago'), '2026-02-28');
  assert.equal(localDay(instant, 'Asia/Kathmandu'), '2026-03-01');
});

test('the header and the window label carry the day', () => {
  assert.equal(reportHeader(instant, 'Asia/Tokyo'), 'Report 2026-03-01');
  assert.equal(windowLabel(instant, new Date('2026-03-02T02:30:00Z'), 'America/Santiago'), '2026-02-28..2026-03-01');
});

test('the day is written with a four-digit year', () => {
  assert.equal(localDay(new Date('0999-06-15T12:00:00Z'), 'UTC'), '0999-06-15');
  assert.equal(reportHeader(new Date('0999-06-15T12:00:00Z'), 'UTC'), 'Report 0999-06-15');
});
