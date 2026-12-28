import assert from 'node:assert/strict';
import { mkdtemp, readFile, rm } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { test } from 'node:test';
import { installTheme } from '../src/install.js';
import { resolveTheme } from '../src/resolve.js';

async function themes(t) {
  const dir = await mkdtemp(path.join(os.tmpdir(), 'themes-'));
  t.after(() => rm(dir, { recursive: true, force: true }));
  return dir;
}

const pack = (fields) => JSON.stringify({ id: 'base', ...fields });

test('installs the files of a pack', async (t) => {
  const dir = await themes(t);
  const result = await installTheme(dir, pack({ files: [{ path: 'fonts/mono.css', content: 'a{}' }] }));
  assert.deepEqual(result, { id: 'base', files: 1 });
  assert.equal(await readFile(path.join(dir, 'base', 'assets', 'fonts', 'mono.css'), 'utf8'), 'a{}');
});

test('resolves references and inherited tokens', async (t) => {
  const dir = await themes(t);
  await installTheme(dir, pack({ tokens: { 'color.accent': '#111', 'link.color': '{color.accent}' } }));
  await installTheme(dir, pack({ id: 'dark', extends: 'base', tokens: { 'page.color': '#000' } }));
  assert.deepEqual(await resolveTheme(dir, 'dark'), {
    'color.accent': '#111',
    'link.color': '#111',
    'page.color': '#000',
  });
});

test('refuses a bad id and a missing theme', async (t) => {
  const dir = await themes(t);
  await assert.rejects(installTheme(dir, pack({ id: 'No Good' })), /invalid theme id/);
  await assert.rejects(resolveTheme(dir, 'ghost'), /not installed/);
});
