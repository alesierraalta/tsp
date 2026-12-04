#!/usr/bin/env node
import { createHash } from 'node:crypto';
import { execSync } from 'node:child_process';
import fs from 'node:fs';
import path from 'node:path';
import { createRequire } from 'node:module';

function parseArgs(argv) {
  const args = {};
  for (let i = 2; i < argv.length; i++) {
    const k = argv[i];
    if (k.startsWith('--') && i + 1 < argv.length) {
      args[k.slice(2)] = argv[++i];
    }
  }
  return args;
}

function fail(code, message) {
  process.stderr.write(message.trimEnd() + '\n');
  process.exit(code);
}

function loadJSON(filePath) {
  return JSON.parse(fs.readFileSync(filePath, 'utf8'));
}

function resolvePlaywright() {
  const require = createRequire(import.meta.url);
  const candidates = [];
  if (process.env.SCREEN_FLOW_PLAYWRIGHT_DIR) {
    candidates.push(path.join(process.env.SCREEN_FLOW_PLAYWRIGHT_DIR, 'playwright'));
  } else {
    candidates.push(path.join(process.cwd(), 'node_modules', 'playwright'));
  }
  if (process.env.SCREEN_FLOW_NO_GLOBAL_PLAYWRIGHT !== '1') {
    try {
      const globalRoot = execSync('npm root -g', { encoding: 'utf8', stdio: ['ignore', 'pipe', 'ignore'] }).trim();
      if (globalRoot) {
        candidates.push(path.join(globalRoot, 'playwright'));
      }
    } catch {
      // ignore if npm is unavailable
    }
  }
  for (const candidate of candidates) {
    try {
      return require(candidate);
    } catch {
      // try next
    }
  }
  return null;
}

function getLocator(page, step) {
  if (step.role) {
    const opts = {};
    if (step.name !== undefined) opts.name = step.name;
    if (step.exact !== undefined) opts.exact = step.exact;
    return page.getByRole(step.role, opts);
  }
  if (step.text !== undefined) {
    return page.getByText(step.text, { exact: step.exact ?? false });
  }
  if (step.selector) {
    return page.locator(step.selector);
  }
  throw new Error(`Step ${step.type} requires role, text, or selector`);
}

async function main() {
  const args = parseArgs(process.argv);
  const targetPath = args.target;
  const recipePath = args.recipe;
  const outDir = args.out || 'screen-flow-out';

  if (!targetPath || !fs.existsSync(targetPath)) {
    fail(
      2,
      `Refused: target declaration not found (${targetPath || 'none'}). Declare docs/testing/screen-target.json with { "url": "<running-url>", "shared": true|false, "account": { "storageState": "<path>" } | null }. Recipe stays unmeasured.`
    );
  }

  let target;
  try {
    target = loadJSON(targetPath);
  } catch (err) {
    fail(2, `Refused: invalid target file ${targetPath} (${err.message}). Declare url, shared, account in screen-target.json. Recipe stays unmeasured.`);
  }
  if (!target || typeof target.url !== 'string' || !target.url.trim()) {
    fail(2, `Refused: target ${targetPath} is missing "url". Declare { "url": "...", "shared": true|false, "account": ... } in screen-target.json. Recipe stays unmeasured.`);
  }

  if (!recipePath || !fs.existsSync(recipePath)) {
    fail(2, `Refused: recipe file not found (${recipePath || 'none'}).`);
  }
  const recipe = loadJSON(recipePath);

  const writes = Array.isArray(recipe.writes) ? recipe.writes : [];
  const hasAccount = Boolean(target.account && target.account.storageState);
  if (writes.length > 0 && target.shared === true && !hasAccount) {
    fail(
      3,
      `Refused: recipe "${recipe.id}" writes data (${writes.join(', ')}) on a shared environment without a declared account. Provide account.storageState in ${targetPath}.`
    );
  }

  const pw = resolvePlaywright();
  if (!pw) {
    fail(4, `unavailable: playwright is not installed in project node_modules or global npm root; recipe "${recipe.id}" stays unmeasured.`);
  }

  fs.mkdirSync(outDir, { recursive: true });

  const browser = await pw.chromium.launch({ headless: true });
  const contextOpts = {};
  if (hasAccount && fs.existsSync(target.account.storageState)) {
    contextOpts.storageState = target.account.storageState;
  }
  const context = await browser.newContext(contextOpts);
  const page = await context.newPage();

  const consoleErrors = [];
  const failedRequests = [];
  let screenRequests = [];
  let stepRequests = [];
  let clickStates = [];
  let anchors = new Map();
  let windowStart = { requests: 0, clicks: 0, label: ' since the screen loaded' };
  let currentScreen = '/';

  page.on('console', (msg) => {
    if (msg.type() === 'error') {
      consoleErrors.push(msg.text());
    }
  });
  page.on('pageerror', (err) => {
    consoleErrors.push(String(err));
  });
  page.on('response', (res) => {
    if (res.status() >= 400) {
      const u = new URL(res.url());
      failedRequests.push({ method: res.request().method(), path: u.pathname, status: res.status() });
    }
  });
  page.on('requestfailed', (req) => {
    const u = new URL(req.url());
    failedRequests.push({ method: req.method(), path: u.pathname, error: req.failure()?.errorText || 'failed' });
  });
  page.on('request', (req) => {
    const u = new URL(req.url());
    const entry = { method: req.method(), path: u.pathname };
    screenRequests.push(entry);
    stepRequests.push(entry);
  });

  const stepResults = [];
  let allPassed = true;

  // A requestCount/disabledWhilePending assert reads only its own window: since the step named
  // by `since` (an earlier screenshot step), else since the previous such assert, else since the
  // screen loaded. Each assert moves the default window to its own end.
  function assertWindow(step) {
    if (step.since !== undefined) {
      const anchor = anchors.get(step.since);
      if (!anchor) {
        throw new Error(`assert "since" names no earlier screenshot step: "${step.since}"`);
      }
      const label = ` since "${step.since}"`;
      windowStart = { requests: screenRequests.length, clicks: clickStates.length, label };
      return { requests: anchor.requests, clicks: anchor.clicks, label };
    }
    const win = { ...windowStart };
    windowStart = { requests: screenRequests.length, clicks: clickStates.length, label: ' since the previous count assert' };
    return win;
  }

  try {
    const steps = Array.isArray(recipe.steps) ? recipe.steps : [];
    for (let i = 0; i < steps.length; i++) {
      const step = steps[i];
      stepRequests = [];
      let status = 'passed';
      let expected = step.type;
      let actual = 'ok';
      let screenshotPath = null;
      let disabledState = null;

      try {
        switch (step.type) {
          case 'goto': {
            currentScreen = step.path || '/';
            screenRequests = [];
            clickStates = [];
            anchors = new Map();
            windowStart = { requests: 0, clicks: 0, label: ' since the screen loaded' };
            const dest = new URL(currentScreen, target.url).toString();
            expected = `navigate to ${currentScreen}`;
            await page.goto(dest, { waitUntil: 'domcontentloaded', timeout: step.timeout ?? 10000 });
            actual = `navigated to ${currentScreen}`;
            break;
          }
          case 'waitFor': {
            const loc = getLocator(page, step);
            expected = `visible ${step.text ?? step.name ?? step.selector}`;
            await loc.first().waitFor({ state: 'visible', timeout: step.timeout ?? 10000 });
            actual = 'visible';
            break;
          }
          case 'fill': {
            const loc = getLocator(page, step);
            expected = `fill "${step.value}"`;
            await loc.first().fill(step.value ?? '');
            actual = 'filled';
            break;
          }
          case 'click': {
            const loc = getLocator(page, step).first();
            expected = `click ${step.name ?? step.selector ?? 'element'}`;
            const wasDisabled = await loc.isDisabled().catch(() => false);
            if (wasDisabled) {
              disabledState = { disabled: true, ariaDisabled: await loc.getAttribute('aria-disabled') };
              clickStates.push(true);
              actual = 'control already disabled while pending';
            } else {
              await loc.click({ force: true, timeout: step.timeout ?? 5000 });
              const post = await loc.evaluate((el) => ({
                disabled: Boolean(el.disabled),
                ariaDisabled: el.getAttribute('aria-disabled'),
              })).catch(() => ({ disabled: false, ariaDisabled: null }));
              disabledState = post;
              clickStates.push(Boolean(post.disabled) || post.ariaDisabled === 'true');
              actual = `clicked (disabled=${post.disabled}, aria-disabled=${post.ariaDisabled})`;
            }
            break;
          }
          case 'press': {
            const loc = getLocator(page, step).first();
            expected = `press ${step.key}`;
            await loc.press(step.key);
            actual = `pressed ${step.key}`;
            break;
          }
          case 'hover': {
            const loc = getLocator(page, step).first();
            expected = `hover ${step.name ?? step.selector}`;
            await loc.hover();
            actual = 'hovered';
            break;
          }
          case 'scroll': {
            expected = `scroll (${step.dx ?? 0}, ${step.dy ?? 0})`;
            await page.mouse.wheel(step.dx ?? 0, step.dy ?? 0);
            actual = 'scrolled';
            break;
          }
          case 'wait': {
            expected = `wait ${step.ms ?? 500}ms`;
            await page.waitForTimeout(step.ms ?? 500);
            actual = 'waited';
            break;
          }
          case 'screenshot': {
            const file = path.join(outDir, `${step.name || `step-${i}`}.png`);
            expected = `screenshot ${path.basename(file)}`;
            await page.screenshot({ path: file });
            screenshotPath = file;
            if (step.name) {
              anchors.set(step.name, { requests: screenRequests.length, clicks: clickStates.length });
            }
            actual = `saved ${path.basename(file)}`;
            break;
          }
          case 'assert': {
            const file = path.join(outDir, `assert-${i}.png`);
            await page.screenshot({ path: file });
            screenshotPath = file;

            if (step.check === 'textVisible') {
              expected = `textVisible "${step.text}"`;
              const visible = await page.getByText(step.text, { exact: step.exact ?? false }).first().isVisible();
              actual = `visible=${visible}`;
              if (!visible) status = 'failed';
            } else if (step.check === 'elementHidden') {
              expected = `elementHidden ${step.name ?? step.text ?? step.selector}`;
              const hidden = await getLocator(page, step).first().isHidden();
              actual = `hidden=${hidden}`;
              if (!hidden) status = 'failed';
            } else if (step.check === 'ariaPressed') {
              expected = `ariaPressed=${step.value}`;
              const val = await getLocator(page, step).first().getAttribute('aria-pressed');
              actual = `aria-pressed=${val}`;
              if (val !== String(step.value)) status = 'failed';
            } else if (step.check === 'requestCount') {
              const win = assertWindow(step);
              const matching = screenRequests.slice(win.requests).filter((r) => r.method === step.method && r.path === step.path);
              expected = `requestCount ${step.method} ${step.path} == ${step.equals}${win.label}`;
              actual = `requestCount ${step.method} ${step.path} == ${matching.length}${win.label}`;
              if (matching.length !== step.equals) status = 'failed';
            } else if (step.check === 'disabledWhilePending') {
              const win = assertWindow(step);
              const observed = clickStates.slice(win.clicks);
              const states = observed.map((disabled) => (disabled ? 'disabled' : 'enabled')).join(', ');
              expected = `disabledWhilePending == true for every click${win.label}`;
              actual = observed.length === 0
                ? `disabledWhilePending saw no click${win.label}`
                : `disabledWhilePending == ${observed.every(Boolean)}${win.label} (${states})`;
              if (observed.length === 0 || !observed.every(Boolean)) status = 'failed';
            } else {
              expected = `assert ${step.check}`;
              actual = `unsupported check ${step.check}`;
              status = 'failed';
            }
            break;
          }
          default:
            status = 'failed';
            actual = `unsupported step type ${step.type}`;
        }
      } catch (err) {
        status = 'failed';
        actual = err.message || String(err);
      }

      if (status === 'failed') allPassed = false;

      stepResults.push({
        index: i,
        screen: currentScreen,
        type: step.type,
        check: step.check ?? null,
        status,
        expected,
        actual,
        requests: stepRequests.slice(),
        disabledState,
        screenshot: screenshotPath,
      });
    }
  } finally {
    await browser.close();
  }

  const report = {
    recipe: recipe.id,
    target: target.url,
    passed: allPassed,
    consoleErrors,
    failedRequests,
    steps: stepResults,
  };

  const reportBytes = Buffer.from(JSON.stringify(report, null, 2) + '\n', 'utf8');
  const reportFile = path.join(outDir, 'report.json');
  fs.writeFileSync(reportFile, reportBytes);
  const digest = createHash('sha256').update(reportBytes).digest('hex');

  // Human-readable report grouped by screen (S6)
  const lines = [];
  lines.push(`Recipe: ${recipe.id} (${allPassed ? 'PASSED' : 'FAILED'})`);
  lines.push(`Target: ${target.url}`);
  let lastScreen = null;
  for (const s of stepResults) {
    if (s.screen !== lastScreen) {
      lines.push(`\nScreen: ${s.screen}`);
      lastScreen = s.screen;
    }
    const label = s.check ? `${s.type}:${s.check}` : s.type;
    lines.push(`  [${s.status.toUpperCase()}] #${s.index} ${label} — expected: ${s.expected} | actual: ${s.actual}`);
    if (s.requests.length > 0) {
      lines.push(`    requests: ${s.requests.map((r) => `${r.method} ${r.path}`).join(', ')}`);
    }
  }
  if (consoleErrors.length > 0) {
    lines.push(`\nConsole errors (${consoleErrors.length}): ${consoleErrors.join(' | ')}`);
  }
  if (failedRequests.length > 0) {
    lines.push(`\nFailed requests (${failedRequests.length}): ${JSON.stringify(failedRequests)}`);
  }
  lines.push(`sha256:${digest}`);

  process.stdout.write(lines.join('\n') + '\n');
  process.exit(allPassed ? 0 : 1);
}

main().catch((err) => {
  fail(1, `Runner error: ${err.stack || err.message || String(err)}`);
});
