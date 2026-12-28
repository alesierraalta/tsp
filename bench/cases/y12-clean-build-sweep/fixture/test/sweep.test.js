import assert from 'node:assert/strict';
import { mkdirSync, mkdtempSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { toPattern } from '../src/pattern.js';
import { summary } from '../src/summary.js';
import { sweep } from '../src/sweep.js';

function folder(t) {
  const dir = mkdtempSync(join(tmpdir(), 'sweep-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  for (const name of ['a.log', 'b.log', 'a.txt']) writeFileSync(join(dir, name), 'x');
  mkdirSync(join(dir, 'old.log'));
  return dir;
}

test('the glob covers the whole name and dots are literal', () => {
  assert.ok(toPattern('*.log').test('.debug.log'));
  assert.ok(!toPattern('a.log').test('axlog'));
  assert.ok(toPattern('?.txt').test('é.txt'));
  assert.throws(() => toPattern(''), RangeError);
});

test('sweep deletes the matching files only', (t) => {
  const dir = folder(t);
  assert.deepEqual(sweep(dir, '*.log'), ['a.log', 'b.log']);
  assert.deepEqual(readdirSync(dir).sort(), ['a.txt', 'old.log']);
});

test('a dry run deletes nothing', (t) => {
  const dir = folder(t);
  assert.deepEqual(sweep(dir, '*', { dryRun: true }), ['a.log', 'a.txt', 'b.log']);
  assert.equal(readdirSync(dir).length, 4);
});

test('summary counts', () => {
  assert.equal(summary(['a'], true), 'would remove 1 file');
  assert.equal(summary([], false), 'removed 0 files');
});
