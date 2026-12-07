import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { resolvePlaywright, startServer } from '../../../assets/skills/test-strategy/assets/playwright-helper.mjs';

test('submit button is disabled while request is pending', async (t) => {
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
    await page.fill('#display-name', 'Ada Lovelace');
    const pendingDisabledPromise = page.evaluate(() => {
      return new Promise((resolve) => {
        const statusEl = document.getElementById('status');
        const btn = document.getElementById('submit-btn');
        const check = () => {
          if (statusEl.textContent === 'Saving...') {
            resolve(btn.disabled);
            return true;
          }
          return false;
        };
        if (check()) return;
        const observer = new MutationObserver(() => {
          if (check()) observer.disconnect();
        });
        observer.observe(statusEl, { childList: true, characterData: true, subtree: true });
      });
    });
    await page.click('#submit-btn');
    const disabledWhilePending = await pendingDisabledPromise;
    assert.equal(disabledWhilePending, true, 'expected #submit-btn to be disabled while pending');
    await page.waitForFunction(() => document.getElementById('status').textContent === 'Saved');
    const disabledAfter = await page.locator('#submit-btn').isDisabled();
    assert.equal(disabledAfter, false, 'expected #submit-btn to be re-enabled after save');
  } finally {
    await browser.close();
    server.close();
  }
});

test('fileURLToPath resolves paths with spaces and encoded characters', async () => {
  const tmpRoot = fs.mkdtempSync(path.join(os.tmpdir(), 'x22 space%20test '));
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
