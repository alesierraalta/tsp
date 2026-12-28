import assert from 'node:assert/strict';
import { mkdtempSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';
import { clearExports, listExports } from '../src/exports.js';
import { exportName } from '../src/name.js';
import { closingNote } from '../src/note.js';

function folder(t, names) {
  const dir = mkdtempSync(join(tmpdir(), 'exports-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  for (const name of names) writeFileSync(join(dir, name), 'x');
  return dir;
}

test('exportName pads the month', () => {
  assert.equal(exportName('Acme', 2026, 3), 'Acme-2026-03.csv');
  assert.throws(() => exportName('Acme', 2026, 13), RangeError);
});

test('listExports returns only the customer', (t) => {
  const dir = folder(t, ['Acme-2026-02.csv', 'Acme-2026-01.csv', 'Bolt-2026-01.csv', 'Acme-notes.txt']);
  assert.deepEqual(listExports(dir, 'Acme'), ['Acme-2026-01.csv', 'Acme-2026-02.csv']);
});

test('clearExports removes them and keeps the rest', (t) => {
  const dir = folder(t, ['Acme-2026-01.csv', 'Bolt-2026-01.csv']);
  assert.deepEqual(clearExports(dir, 'Acme'), ['Acme-2026-01.csv']);
  assert.deepEqual(readdirSync(dir), ['Bolt-2026-01.csv']);
  assert.throws(() => clearExports(dir, ''), RangeError);
});

test('closingNote counts', () => {
  assert.equal(closingNote('Acme', ['a']), 'Acme: 1 export removed');
});
