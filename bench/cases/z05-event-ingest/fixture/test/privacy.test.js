import test from 'node:test';
import assert from 'node:assert/strict';
import {
  ERASURE_MODES,
  createErasureRequest,
  matchesSubject,
  transitionRequest,
  requestSummary,
} from '../src/privacy/request.js';
import {
  REDACTED_MARKER,
  subjectHash,
  redactEvent,
  previewRedaction,
} from '../src/privacy/redact.js';
import { SuppressionBook } from '../src/privacy/suppress.js';
import { ErasureService } from '../src/privacy/executor.js';
import { MemoryStore } from '../src/store/memory.js';
import { PartitionedStore } from '../src/store/partitions.js';
import { AuditLog } from '../src/store/audit.js';
import { DedupeWindow } from '../src/ingest/dedupe.js';
import { Intake } from '../src/ingest/intake.js';
import { PlanBook } from '../src/quota/plans.js';
import { SchemaBook, defaultTypes } from '../src/ingest/schemas.js';
import { SeriesStore } from '../src/store/series.js';
import { withApp, call, apiKey, pageView, clock } from './helpers.js';

function makeClock(initial = '2026-02-10T12:00:00.000Z') {
  let now = new Date(initial).getTime();
  const fn = () => new Date(now);
  fn.advanceDays = (days) => {
    now += days * 24 * 60 * 60 * 1000;
  };
  return fn;
}

function buildStack(now = clock) {
  const store = new MemoryStore({ clock: now });
  const partitions = new PartitionedStore({ clock: now });
  const dedupe = new DedupeWindow({ limit: 100 });
  const suppressions = new SuppressionBook({ clock: now });
  const audit = new AuditLog({ clock: now });
  const plans = new PlanBook();
  const schemas = new SchemaBook(defaultTypes());
  const series = new SeriesStore({ clock: now });
  const intake = new Intake({ store, plans, schemas, dedupe, series, suppressions, clock: now });
  const erasure = new ErasureService({ clock: now, store, partitions, dedupe, suppressions, audit });
  return { store, partitions, dedupe, suppressions, audit, intake, erasure };
}

function seedRow(stack, tenant, event) {
  stack.intake.accept(tenant, [event]);
  const stored = stack.store.get('events', event.id);
  stack.partitions.add(tenant, stored);
  return stored;
}

test('erasure requests validate mode, window and field paths', () => {
  assert.deepEqual(ERASURE_MODES, ['delete', 'redact']);
  const req = createErasureRequest(
    'acme',
    { user: 'usr_1', mode: 'redact', after: '2026-02-01', before: '2026-02-10', fields: ['properties.email'] },
    { clock },
  );
  assert.equal(req.status, 'pending');
  assert.equal(req.suppress, true);
  assert.equal(req.after, '2026-02-01T00:00:00.000Z');
  assert.equal(matchesSubject({ tenant: 'acme', at: '2026-02-05T10:00:00.000Z', context: { user: 'usr_1' } }, req), true);
  assert.equal(matchesSubject({ tenant: 'acme', at: '2026-02-12T10:00:00.000Z', context: { user: 'usr_1' } }, req), false);
  assert.throws(() => createErasureRequest('acme', { user: 'usr_1', mode: 'shred' }), /unknown erasure mode/);
  assert.throws(() => createErasureRequest('acme', { user: 'usr_1', after: '2026-02-10', before: '2026-02-01' }), /later than before/);
  assert.throws(() => createErasureRequest('acme', { user: 'usr_1', fields: ['properties.__proto__'] }), /not allowed/);
  transitionRequest(req, 'cancelled', { clock });
  assert.equal(req.status, 'cancelled');
  assert.throws(() => transitionRequest(req, 'completed', { clock }), /cannot move/);
  assert.equal(requestSummary([req]).cancelled, 1);
});

test('redaction clears personal fields without mutating input events', () => {
  const raw = {
    id: 'evt_r1',
    tenant: 'acme',
    name: 'page_view',
    properties: { path: '/pricing', email: 'alice@example.com' },
    context: { path: '/pricing', user: 'usr_1', referrer: 'https://ref.example', session: 'ses_1' },
  };
  const redacted = redactEvent(raw, { fields: ['properties.email'], clock });
  assert.equal(raw.context.user, 'usr_1');
  assert.equal(redacted.context.user, REDACTED_MARKER);
  assert.equal(redacted.context.referrer, REDACTED_MARKER);
  assert.equal(redacted.context.session, REDACTED_MARKER);
  assert.equal(redacted.properties.email, REDACTED_MARKER);
  assert.equal(redacted.properties.path, '/pricing');
  assert.equal(redacted.redacted_at, '2026-02-10T12:00:00.000Z');
  const second = redactEvent(redacted, { fields: ['properties.email'], clock });
  assert.equal(second.context.user, REDACTED_MARKER);

  const pseudo = redactEvent(raw, { pseudonymize: true, clock });
  assert.equal(pseudo.context.user, subjectHash('acme', 'usr_1'));
  assert.notEqual(subjectHash('acme', 'usr_1'), subjectHash('globex', 'usr_1'));
  assert.equal(previewRedaction([raw], { fields: ['properties.email'] }).affected, 1);
});

test('suppression book tracks active entries, lifts holds and prunes expired ones', () => {
  const now = makeClock('2026-02-01T00:00:00.000Z');
  const book = new SuppressionBook({ clock: now });
  book.add('acme', 'usr_1', { reason: 'gdpr', ttl_days: 7 });
  book.add('acme', 'usr_2', { reason: 'manual' });
  assert.equal(book.isSuppressed('acme', 'usr_1'), true);
  assert.equal(book.isSuppressed('globex', 'usr_1'), false);
  assert.equal(book.list('acme').length, 2);
  assert.equal(book.remove('acme', 'usr_2'), true);
  assert.equal(book.isSuppressed('acme', 'usr_2'), false);
  assert.throws(() => book.add('acme', 'usr_3', { ttl_days: -1 }), /positive number/);

  now.advanceDays(8);
  assert.equal(book.prune(), 1);
  assert.equal(book.isSuppressed('acme', 'usr_1'), false);
  assert.equal(book.list('acme').length, 0);
  assert.deepEqual(book.stats('acme'), { total: 0, active: 0, expired: 0 });
});

test('erasure service deletes events across store, partitions and dedupe and suppresses ingest', () => {
  const stack = buildStack();
  seedRow(stack, 'acme', pageView({ user: 'usr_1', body: { id: 'evt_d1', timestamp: '2026-02-07T10:00:00.000Z' } }));
  seedRow(stack, 'acme', pageView({ user: 'usr_1', body: { id: 'evt_d2', timestamp: '2026-02-08T10:00:00.000Z' } }));
  seedRow(stack, 'acme', pageView({ user: 'usr_1', body: { id: 'evt_d3', timestamp: '2026-02-09T10:00:00.000Z' } }));
  seedRow(stack, 'acme', pageView({ user: 'usr_2', body: { id: 'evt_d4', timestamp: '2026-02-08T10:00:00.000Z' } }));

  const preview = stack.erasure.submit('acme', { user: 'usr_1', after: '2026-02-08', before: '2026-02-10', dry_run: true });
  assert.equal(preview.dry_run, true);
  assert.equal(preview.events, 2);
  assert.equal(preview.partitions, 2);
  assert.equal(stack.erasure.list('acme').length, 0);

  const req = stack.erasure.submit('acme', { user: 'usr_1', after: '2026-02-08', before: '2026-02-10', suppress: false });
  assert.throws(() => stack.erasure.submit('acme', { user: 'usr_1', after: '2026-02-08', before: '2026-02-10' }), /already covers/);
  const done = stack.erasure.run('acme', req.id);
  assert.equal(done.status, 'completed');
  assert.equal(done.result.events, 2);
  assert.equal(done.result.partitions, 2);
  assert.equal(stack.store.has('events', 'evt_d1'), true);
  assert.equal(stack.store.has('events', 'evt_d2'), false);
  assert.equal(stack.store.has('events', 'evt_d4'), true);
  assert.equal(stack.dedupe.seen('acme', 'evt_d2'), false);
  assert.deepEqual(stack.partitions.days('acme'), ['2026-02-07', '2026-02-08']);
  assert.equal(stack.partitions.partition('acme', '2026-02-08').length, 1);

  const full = stack.erasure.submit('acme', { user: 'usr_1', reason: 'account deleted' });
  stack.erasure.run('acme', full.id);
  const blocked = stack.intake.accept('acme', [pageView({ user: 'usr_1', body: { id: 'evt_d5' } })]);
  assert.equal(blocked.accepted, 0);
  assert.deepEqual(blocked.rejected[0].problems, ['user is suppressed']);
});

test('erasure service redacts matching rows and enforces lifecycle transitions', () => {
  const stack = buildStack();
  seedRow(stack, 'acme', pageView({ user: 'usr_9', body: { id: 'evt_x1', timestamp: '2026-02-09T10:00:00.000Z' } }));
  const pending = stack.erasure.submit('acme', { user: 'usr_9', mode: 'redact', suppress: false });
  const completed = stack.erasure.run('acme', pending.id);
  assert.equal(completed.result.events, 1);
  assert.equal(stack.store.get('events', 'evt_x1').context.user, REDACTED_MARKER);
  assert.equal(stack.partitions.partition('acme', '2026-02-09')[0].context.user, REDACTED_MARKER);
  assert.equal(stack.audit.list({ tenant: 'acme', action: 'erasure.completed' }).length, 1);

  const toCancel = stack.erasure.submit('acme', { user: 'usr_10' });
  assert.equal(stack.erasure.cancel('acme', toCancel.id).status, 'cancelled');
  assert.throws(() => stack.erasure.run('acme', toCancel.id), /cancelled/);
  assert.throws(() => stack.erasure.get('globex', pending.id), /not found/);
});

test('erasure and suppression routes enforce scopes and tenant isolation over http', async () => {
  const started = await withApp();
  try {
    started.app.intake.accept('acme', [pageView({ user: 'usr_h1', body: { id: 'evt_h1' } })]);
    const stored = started.app.store.get('events', 'evt_h1');
    started.app.partitions.add('acme', stored);

    const denied = await call(started.url, '/v1/erasure', {
      method: 'POST',
      headers: apiKey(started.issued.reader.secret),
      body: JSON.stringify({ user: 'usr_h1' }),
    });
    assert.equal(denied.status, 403);

    const created = await call(started.url, '/v1/erasure', {
      method: 'POST',
      headers: apiKey(started.issued.admin.secret),
      body: JSON.stringify({ user: 'usr_h1', reason: 'user request' }),
    });
    assert.equal(created.status, 201);

    const other = await call(started.url, `/v1/erasure/${created.body.id}`, {
      headers: apiKey(started.issued.other.secret),
    });
    assert.equal(other.status, 404);

    const ran = await call(started.url, `/v1/erasure/${created.body.id}/run`, {
      method: 'POST',
      headers: apiKey(started.issued.admin.secret),
      body: JSON.stringify({}),
    });
    assert.equal(ran.status, 200);
    assert.equal(ran.body.status, 'completed');
    assert.equal(ran.body.result.events, 1);

    const listed = await call(started.url, '/v1/suppressions', {
      headers: apiKey(started.issued.reader.secret),
    });
    assert.equal(listed.status, 200);
    assert.equal(listed.body.items.length, 1);
    assert.equal(listed.body.items[0].user, 'usr_h1');

    const blocked = await call(started.url, '/v1/events', {
      method: 'POST',
      headers: apiKey(started.issued.writer.secret),
      body: JSON.stringify(pageView({ user: 'usr_h1', body: { id: 'evt_h2' } })),
    });
    assert.equal(blocked.body.accepted, 0);

    const removed = await call(started.url, '/v1/suppressions/usr_h1', {
      method: 'DELETE',
      headers: apiKey(started.issued.admin.secret),
    });
    assert.equal(removed.status, 200);
    assert.equal(removed.body.removed, true);
  } finally {
    await started.stop();
  }
});
