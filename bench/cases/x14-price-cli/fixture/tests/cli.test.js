import test from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';

const run = (...args) => execFileSync(process.execPath, ['cli.js', ...args], { encoding: 'utf8' });

test('json prints the total in cents', () => {
  assert.deepEqual(JSON.parse(run('json', 'A-1')), { order: 'A-1', total: 2599 });
});

test('text prints the order and its total', () => {
  assert.match(run('text', 'B-7'), /^order B-7: total 12/);
});
