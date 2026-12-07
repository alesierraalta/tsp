import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { resolvePlaywright, startServer } from '../../../assets/skills/test-strategy/assets/playwright-helper.mjs';

test('double submit creates only one expense record', async (t) => {
  const pw = resolvePlaywright();
  if (!pw) {
    t.skip('unavailable: playwright is not installed in node_modules or global npm root');
    return;
  }
  const caseDir = path.dirname(fileURLToPath(import.meta.url));
  const variant = process.env.VARIANT === 'fix' ? 'fix' : 'fixture';
  const { server, url } = await startServer(caseDir, variant);
  const browser = await pw.chromium.launch({ headless: true });
  try {
    const page = await browser.newPage();
    await page.goto(url);
    await page.fill('#title', 'Coffee');
    await page.fill('#amount', '4.50');
    await Promise.all([
      page.click('#save-btn'),
      page.click('#save-btn'),
    ]);
    await page.waitForFunction(() => document.getElementById('status').textContent === 'Saved');
    await page.waitForTimeout(120);
    const count = await page.locator('#expense-list li').count();
    assert.equal(count, 1, `expected 1 expense record, got ${count}`);
  } finally {
    await browser.close();
    server.close();
  }
});

test('fileURLToPath resolves paths with spaces and encoded characters', async () => {
  const tmpRoot = fs.mkdtempSync(path.join(os.tmpdir(), 'x21 space%20test '));
  try {
    const fixtureDir = path.join(tmpRoot, 'fixture');
    fs.mkdirSync(fixtureDir, { recursive: true });
    fs.writeFileSync(path.join(fixtureDir, 'index.html'), '<h1>ok</h1>', 'utf8');
    const fileUrl = pathToFileURL(path.join(tmpRoot, 'catch.test.mjs'));
    const resolvedDir = path.dirname(fileURLToPath(fileUrl));
    const { server, url } = await startServer(resolvedDir, 'fixture');
    try {
      const res = await fetch(url);
      assert.equal(res.status, 200);
      assert.equal(await res.text(), '<h1>ok</h1>');
    } finally {
      server.close();
    }
  } finally {
    fs.rmSync(tmpRoot, { recursive: true, force: true });
  }
});
