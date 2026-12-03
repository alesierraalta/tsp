import test from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const root = fileURLToPath(new URL('..', import.meta.url));

function run(...args) {
  return execFileSync(process.execPath, ['cli.js', ...args], { cwd: root, encoding: 'utf8' });
}

test('uploads parts and completes a session', () => {
  const session = run('--sequence', 'recordings/happy.txt');
  assert.equal(session, 'start=true state=uploading\nrecord=true state=uploading\ncomplete=true state=completed\n');
});

test('refuses a completion with too few parts', () => {
  assert.equal(run('complete', '1'), 'complete=false state=ready\n');
});

test('reads the recorded sequence', () => {
  assert.ok(readFileSync(new URL('../recordings/sequence.txt', import.meta.url), 'utf8').includes('complete 3'));
});
