import test from 'node:test';
import assert from 'node:assert/strict';
import {
  TRAIN_STATES,
  TrainBook,
  canTransitionTrain,
  evaluateTrainReadiness,
  normalizeTrain,
  trainProgress,
  trainWindow,
} from '../src/domain/trains.js';
import {
  trainDurationReport,
  trainExport,
  trainReadinessCsv,
  trainRows,
  trainScheduleTable,
  trainSummary,
} from '../src/reports/trains.js';
import { trainPage, trainsPage, trainsTable } from '../src/views/trains.js';
import { ReleaseBook } from '../src/domain/releases.js';
import { IncidentBook } from '../src/domain/incidents.js';
import { FreezeCalendar } from '../src/domain/freeze.js';
import { PolicyBook } from '../src/domain/policies.js';
import { apiKey, call, clock, FIXED_NOW, releaseInput, TENANT, withApp } from './helpers.js';

function trainInput(overrides = {}) {
  return {
    name: overrides.name ?? 'Weekly train',
    environment: overrides.environment ?? 'staging',
    cut_at: overrides.cut_at ?? '2026-02-10T10:00:00.000Z',
    ship_at: overrides.ship_at ?? '2026-02-10T14:00:00.000Z',
    bake_minutes: overrides.bake_minutes ?? 30,
  };
}

test('a train validates its window, environment and uniqueness', () => {
  assert.deepEqual(TRAIN_STATES, ['open', 'locked', 'baking', 'shipping', 'shipped', 'aborted']);
  assert.equal(canTransitionTrain('open', 'locked'), true);
  assert.equal(canTransitionTrain('open', 'shipped'), false);
  assert.throws(() => normalizeTrain({ name: '', cut_at: '2026-02-10T10:00:00Z', ship_at: '2026-02-10T12:00:00Z' }), /needs a name/);
  assert.throws(() => normalizeTrain(trainInput({ environment: 'qa' })), /not known/);
  assert.throws(() => normalizeTrain(trainInput({ cut_at: '2026-02-10T15:00:00Z', ship_at: '2026-02-10T14:00:00Z' })), /after cut_at/);
  assert.throws(() => normalizeTrain(trainInput({ bake_minutes: -5 })), /non-negative/);

  const book = new TrainBook({ clock });
  const created = book.create({ ...trainInput(), tenant: TENANT });
  assert.equal(created.status, 'open');
  assert.equal(trainProgress(created), 20);
  assert.equal(trainWindow(created).minutes, 240);
  assert.throws(() => book.create({ ...trainInput(), tenant: TENANT }), /already exists/);
  const otherTenant = book.create({ ...trainInput(), tenant: 'globex' });
  assert.notEqual(otherTenant.id, created.id);
  assert.equal(book.list({ tenant: TENANT }).length, 1);
});

test('a train accepts one release per service and tracks attachments until locked', () => {
  const releases = new ReleaseBook({ clock });
  const r1 = releases.create({ ...releaseInput({ service: 'checkout', environment: 'staging' }), tenant: TENANT });
  const r2 = releases.create({ ...releaseInput({ service: 'checkout', version: '1.5.0', environment: 'staging' }), tenant: TENANT });
  const r3 = releases.create({ ...releaseInput({ service: 'billing', environment: 'staging' }), tenant: TENANT });
  const rDev = releases.create({ ...releaseInput({ service: 'search', environment: 'development' }), tenant: TENANT });
  const book = new TrainBook({ clock });
  const train = book.create({ ...trainInput(), tenant: TENANT });

  const withFirst = book.attach(train.id, r1, { tenant: TENANT });
  assert.deepEqual(withFirst.services, ['checkout']);
  assert.throws(() => book.attach(train.id, r1, { tenant: TENANT }), /already in train/);
  assert.throws(() => book.attach(train.id, r2, { tenant: TENANT }), /already has a release/);
  assert.throws(() => book.attach(train.id, rDev, { tenant: TENANT }), /targets development/);

  const withTwo = book.attach(train.id, r3, { tenant: TENANT });
  assert.deepEqual(withTwo.services, ['billing', 'checkout']);
  assert.equal(book.trainsForRelease(r3.id, TENANT).length, 1);

  const detached = book.detach(train.id, r3.id, { tenant: TENANT });
  assert.deepEqual(detached.services, ['checkout']);

  const locked = book.advance(train.id, { tenant: TENANT });
  assert.equal(locked.status, 'locked');
  assert.throws(() => book.attach(train.id, r3, { tenant: TENANT }), /cannot accept releases/);
  assert.throws(() => book.detach(train.id, r1.id, { tenant: TENANT }), /cannot drop releases/);
});

test('a train walks its lifecycle and enforces empty lock and bake time', () => {
  let now = new Date(FIXED_NOW.getTime());
  const book = new TrainBook({ clock: () => now });
  const releases = new ReleaseBook({ clock: () => now });
  const rel = releases.create({ ...releaseInput({ environment: 'staging' }), tenant: TENANT });
  const train = book.create({ ...trainInput({ bake_minutes: 30 }), tenant: TENANT });

  assert.throws(() => book.advance(train.id, { tenant: TENANT }), /at least one release/);
  book.attach(train.id, rel, { tenant: TENANT });
  assert.equal(book.advance(train.id, { tenant: TENANT }).status, 'locked');
  assert.equal(book.advance(train.id, { tenant: TENANT }).status, 'baking');
  assert.throws(() => book.advance(train.id, { tenant: TENANT }), /bake time/);

  now = new Date(FIXED_NOW.getTime() + 31 * 60000);
  assert.equal(book.advance(train.id, { tenant: TENANT }).status, 'shipping');
  const shipped = book.advance(train.id, { tenant: TENANT });
  assert.equal(shipped.status, 'shipped');
  assert.equal(trainProgress(shipped), 100);
  assert.throws(() => book.abort(train.id, { tenant: TENANT }), /is shipped/);
});

test('readiness checks release status, blocking incidents, policy and active freezes', () => {
  const releases = new ReleaseBook({ clock });
  const incidents = new IncidentBook({ clock });
  const freezes = new FreezeCalendar({ clock });
  const policies = new PolicyBook({});
  const book = new TrainBook({ clock });

  const rel = releases.create({ ...releaseInput({ service: 'checkout', environment: 'production' }), tenant: TENANT });
  const train = book.create({
    ...trainInput({ environment: 'production', cut_at: '2026-02-10T10:00:00.000Z', ship_at: '2026-02-10T14:00:00.000Z' }),
    tenant: TENANT,
  });
  book.attach(train.id, rel, { tenant: TENANT });

  const ready = evaluateTrainReadiness(book.get(train.id), [rel], { freezes, incidents, policies, clock, role: 'approver' });
  assert.equal(ready.ready, true);
  assert.equal(ready.state, 'go');

  const refusedRole = evaluateTrainReadiness(book.get(train.id), [rel], { freezes, incidents, policies, clock, role: 'releaser' });
  assert.equal(refusedRole.ready, false);
  assert.equal(refusedRole.blockers[0].code, 'policy_refused');

  incidents.open({ title: 'Checkout errors', severity: 'sev1', service: 'checkout', tenant: TENANT });
  freezes.add({ environment: 'production', from: '2026-02-10T00:00:00.000Z', to: '2026-02-11T00:00:00.000Z', reason: 'audit' });
  const blocked = evaluateTrainReadiness(book.get(train.id), [rel], { freezes, incidents, policies, clock, role: 'approver' });
  assert.equal(blocked.ready, false);
  assert.equal(blocked.blockers.some((entry) => entry.code === 'change_freeze'), true);
  assert.equal(blocked.blockers.some((entry) => entry.code === 'blocking_incident'), true);

  const csv = trainReadinessCsv(blocked);
  assert.equal(csv.includes('train,environment,release,service,version,ready,issues'), true);
  assert.equal(csv.includes('blocking_incident'), true);
});

test('train reports summarize, schedule and export trains', () => {
  const book = new TrainBook({ clock });
  const t1 = book.create({ ...trainInput({ name: 'Alpha', environment: 'development', bake_minutes: 20 }), tenant: TENANT });
  const t2 = book.create({ ...trainInput({ name: 'Beta', environment: 'staging', bake_minutes: 40, cut_at: '2026-02-17T10:00:00.000Z', ship_at: '2026-02-17T12:00:00.000Z' }), tenant: TENANT });
  const rows = trainRows([t1, t2]);
  assert.equal(rows.length, 2);
  const summary = trainSummary([t1, t2]);
  assert.equal(summary.trains, 2);
  assert.equal(summary.mean_bake_minutes, 30);
  assert.equal(trainScheduleTable([t1, t2]).length, 2);
  assert.equal(trainDurationReport([t2])[0].window_minutes, 120);

  const csv = trainExport([t1, t2], 'csv', { now: FIXED_NOW });
  assert.equal(csv.manifest.rows, 2);
  assert.equal(csv.text.includes('Alpha'), true);
  const jsonOut = trainExport([t1], 'json', { now: FIXED_NOW });
  assert.equal(jsonOut.format, 'json');
  assert.equal(JSON.parse(jsonOut.text).rows.length, 1);
  assert.throws(() => trainExport([t1], 'xml'), /not supported/);
});

test('train views render escaped pages and tables', () => {
  const book = new TrainBook({ clock });
  const train = book.create({ ...trainInput({ name: 'Release <script>x</script>' }), tenant: TENANT });
  const listHtml = trainsPage([train], { tenant: TENANT });
  assert.equal(listHtml.includes('Release trains'), true);
  assert.equal(listHtml.includes('<script>x</script>'), false);
  assert.equal(listHtml.includes('&lt;script&gt;x&lt;/script&gt;'), true);
  assert.equal(trainsTable([]).includes('No release trains'), true);

  const detailHtml = trainPage(train, {
    tenant: TENANT,
    releases: [],
    readiness: { train: train.id, environment: train.environment, state: 'go', ready: true, blockers: [] },
  });
  assert.equal(detailHtml.includes('Readiness: go'), true);
  assert.equal(detailHtml.includes('<script>x</script>'), false);
});

test('train routes manage the full lifecycle over http and scope by tenant', async () => {
  const started = await withApp();
  try {
    const globex = started.app.keys.issue('globex', { scopes: ['admin'], label: 'globex' });
    const r1 = await call(started.url, '/releases', {
      method: 'POST',
      headers: apiKey(started.issued.releaser.secret),
      body: JSON.stringify(releaseInput({ service: 'checkout', environment: 'staging', version: '1.0.0' })),
    });
    const r2 = await call(started.url, '/releases', {
      method: 'POST',
      headers: apiKey(started.issued.releaser.secret),
      body: JSON.stringify(releaseInput({ service: 'billing', environment: 'staging', version: '2.0.0' })),
    });
    const created = await call(started.url, '/trains', {
      method: 'POST',
      headers: apiKey(started.issued.releaser.secret),
      body: JSON.stringify(trainInput({ bake_minutes: 0 })),
    });
    assert.equal(created.status, 201);
    assert.equal(created.body.status, 'open');

    const crossTenant = await call(started.url, `/trains/${created.body.id}`, {
      headers: apiKey(globex.secret),
    });
    assert.equal(crossTenant.status, 404);

    assert.equal(
      (await call(started.url, `/trains/${created.body.id}/releases`, {
        method: 'POST',
        headers: apiKey(started.issued.releaser.secret),
        body: JSON.stringify({ release: r1.body.id }),
      })).status,
      200,
    );
    assert.equal(
      (await call(started.url, `/trains/${created.body.id}/releases`, {
        method: 'POST',
        headers: apiKey(started.issued.releaser.secret),
        body: JSON.stringify({ release: r2.body.id }),
      })).status,
      200,
    );

    const listed = await call(started.url, '/trains?service=checkout', {
      headers: apiKey(started.issued.reader.secret),
    });
    assert.equal(listed.body.total, 1);

    const readiness = await call(started.url, `/trains/${created.body.id}/readiness`, {
      headers: apiKey(started.issued.reader.secret),
    });
    assert.equal(readiness.status, 200);
    assert.equal(readiness.body.ready, true);

    assert.equal((await call(started.url, `/trains/${created.body.id}/advance`, { method: 'POST', headers: apiKey(started.issued.releaser.secret), body: '{}' })).body.status, 'locked');
    assert.equal((await call(started.url, `/trains/${created.body.id}/advance`, { method: 'POST', headers: apiKey(started.issued.releaser.secret), body: '{}' })).body.status, 'baking');
    const shipping = await call(started.url, `/trains/${created.body.id}/advance`, {
      method: 'POST',
      headers: apiKey(started.issued.releaser.secret),
      body: '{}',
    });
    assert.equal(shipping.status, 200);
    assert.equal(shipping.body.status, 'shipping');
    assert.equal(shipping.body.deployments.length, 2);

    const shipped = await call(started.url, `/trains/${created.body.id}/advance`, {
      method: 'POST',
      headers: apiKey(started.issued.releaser.secret),
      body: '{}',
    });
    assert.equal(shipped.body.status, 'shipped');

    const exported = await call(started.url, '/trains/export?format=csv', {
      headers: apiKey(started.issued.reader.secret),
    });
    assert.equal(exported.status, 200);
    assert.equal(exported.body.manifest.rows, 1);
    assert.equal(exported.body.data.includes('Weekly train'), true);

    const html = await call(started.url, '/trains', {
      headers: { ...apiKey(started.issued.reader.secret), accept: 'text/html' },
    });
    assert.equal(html.status, 200);
    assert.equal(html.body.html.includes('Weekly train'), true);
  } finally {
    await started.stop();
  }
});

test('a train can be aborted before shipping', async () => {
  const started = await withApp();
  try {
    const created = await call(started.url, '/trains', {
      method: 'POST',
      headers: apiKey(started.issued.releaser.secret),
      body: JSON.stringify(trainInput({ name: 'Cancelled train' })),
    });
    const aborted = await call(started.url, `/trains/${created.body.id}/abort`, {
      method: 'POST',
      headers: apiKey(started.issued.releaser.secret),
      body: JSON.stringify({ reason: 'held for next cycle' }),
    });
    assert.equal(aborted.status, 200);
    assert.equal(aborted.body.status, 'aborted');
    assert.equal(aborted.body.abort_reason, 'held for next cycle');
  } finally {
    await started.stop();
  }
});
