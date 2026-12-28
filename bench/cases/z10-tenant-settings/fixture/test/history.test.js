import test from 'node:test';
import assert from 'node:assert/strict';
import { signToken } from '../src/auth/tokens.js';
import {
  changedPaths,
  cloneValue,
  diffSettings,
  isEmptyDiff,
} from '../src/domain/diff.js';
import { SECRET, call, seedTenant, tokenFor, withApp } from './helpers.js';

const PLATFORM = tokenFor({ sub: 'usr_ops', tenant: '', roles: ['platform'] });

test('diff helpers compute minimal nested diffs cleanly', () => {
  const before = {
    locale: 'en',
    retention_days: 30,
    features: { audit_log: true, exports: true, api_tokens: false },
  };
  const after = {
    locale: 'en',
    retention_days: 90,
    features: { audit_log: true, exports: false, api_tokens: true },
  };

  const diff = diffSettings(before, after);
  assert.deepEqual(diff, {
    retention_days: 90,
    features: { exports: false, api_tokens: true },
  });
  assert.equal(isEmptyDiff(diff), false);
  assert.deepEqual(changedPaths(before, after), [
    'features.api_tokens',
    'features.exports',
    'retention_days',
  ]);
  assert.deepEqual(diffSettings(before, cloneValue(before)), {});
  assert.equal(isEmptyDiff(diffSettings(before, cloneValue(before))), true);
});

test('settings writes record immutable revisions, support diff and rollback', async () => {
  await withApp(async ({ url, app }) => {
    const tenant = seedTenant(app);
    const admin = tokenFor({ sub: 'usr_admin', tenant: tenant.id, roles: ['admin'] });

    const first = await call(url, 'PUT', `/tenants/${tenant.id}/settings`, {
      token: admin,
      body: { retention_days: 90, digest: 'daily' },
    });
    assert.equal(first.status, 200);

    const second = await call(url, 'PATCH', `/tenants/${tenant.id}/settings/features`, {
      token: admin,
      body: { api_tokens: true },
    });
    assert.equal(second.status, 200);

    const list = await call(url, 'GET', `/tenants/${tenant.id}/settings/revisions`, { token: admin });
    assert.equal(list.status, 200);
    assert.equal(list.json.total, 3);
    assert.equal(list.json.rows[0].version, 3);
    assert.equal(list.json.rows[2].version, 1);

    const rev2 = await call(url, 'GET', `/tenants/${tenant.id}/settings/revisions/2`, { token: admin });
    assert.equal(rev2.status, 200);
    assert.equal(rev2.json.settings.retention_days, 90);
    assert.equal(rev2.json.settings.features.api_tokens, false);

    const diff = await call(url, 'GET', `/tenants/${tenant.id}/settings/diff?from=1&to=3`, { token: admin });
    assert.equal(diff.status, 200);
    assert.deepEqual(diff.json.paths, ['digest', 'features.api_tokens', 'retention_days']);

    const rolled = await call(url, 'POST', `/tenants/${tenant.id}/settings/revisions/2/rollback`, {
      token: admin,
    });
    assert.equal(rolled.status, 200);
    assert.equal(rolled.json.version, 4);
    assert.equal(rolled.json.rolled_back_from, 2);
    assert.equal(rolled.json.settings.retention_days, 90);
    assert.equal(rolled.json.settings.features.api_tokens, false);

    const exported = await call(url, 'GET', `/tenants/${tenant.id}/settings/export`, { token: admin });
    assert.equal(exported.status, 200);
    assert.equal(exported.json.format, 'tenant-settings-bundle/v1');
    assert.equal(exported.json.revisions.length, 4);
    assert.equal(exported.json.revisions[0].version, 1);
  });
});

test('revision reset, pruning and validation errors behave cleanly', async () => {
  await withApp(async ({ app }) => {
    const tenant = seedTenant(app);
    assert.throws(() => app.revisions.apply(tenant.id, { retention_days: 0 }), /at least 1/);
    assert.equal(app.revisions.list(tenant.id).total, 0);

    app.revisions.apply(tenant.id, { digest: 'daily' });
    app.revisions.apply(tenant.id, { digest: 'never' });
    app.revisions.reset(tenant.id);
    assert.equal(app.settings.getTenant(tenant.id).digest, 'weekly');
    assert.equal(app.revisions.list(tenant.id).total, 4);

    const pruned = app.revisions.prune(tenant.id, 2);
    assert.equal(pruned.kept, 2);
    assert.equal(pruned.removed, 2);
    assert.equal(app.revisions.latest(tenant.id).version, 4);
    assert.equal(app.revisions.apply(tenant.id, { locale: 'fr' }).version, 5);
    assert.throws(() => app.revisions.prune(tenant.id, 0), /at least 1/);
    assert.throws(() => app.revisions.get(tenant.id, 1), /not found/);
  });
});

test('presets support CRUD, preview, single apply and multi-tenant apply', async () => {
  await withApp(async ({ url, app }) => {
    const t1 = seedTenant(app, { name: 'Alpha' });
    const t2 = seedTenant(app, { name: 'Beta' });
    const admin1 = tokenFor({ sub: 'usr_a', tenant: t1.id, roles: ['admin'] });

    const created = await call(url, 'POST', '/settings/presets', {
      token: PLATFORM,
      body: {
        name: 'Strict Audit',
        description: 'Longer retention and api tokens',
        patch: { retention_days: 365, features: { api_tokens: true } },
      },
    });
    assert.equal(created.status, 201);
    assert.equal(created.json.slug, 'strict-audit');

    const dup = await call(url, 'POST', '/settings/presets', {
      token: PLATFORM,
      body: { name: 'Strict Audit', patch: { digest: 'daily' } },
    });
    assert.equal(dup.status, 409);

    const preview = await call(url, 'POST', `/settings/presets/${created.json.id}/preview`, {
      token: admin1,
      body: { tenant_id: t1.id },
    });
    assert.equal(preview.status, 200);
    assert.equal(preview.json.changed, true);
    assert.equal(preview.json.after.retention_days, 365);
    assert.equal(app.settings.getTenant(t1.id).retention_days, 30);

    const updated = await call(url, 'PUT', `/settings/presets/${created.json.id}`, {
      token: PLATFORM,
      body: { description: 'Updated description' },
    });
    assert.equal(updated.status, 200);
    assert.equal(updated.json.description, 'Updated description');

    const bulk = await call(url, 'POST', `/settings/presets/${created.json.id}/apply-many`, {
      token: PLATFORM,
      body: { tenant_ids: [t1.id, t2.id, t1.id] },
    });
    assert.equal(bulk.status, 200);
    assert.equal(bulk.json.applied, 2);
    assert.equal(app.settings.getTenant(t1.id).retention_days, 365);
    assert.equal(app.settings.getTenant(t2.id).features.api_tokens, true);

    const missing = await call(url, 'POST', `/settings/presets/${created.json.id}/apply-many`, {
      token: PLATFORM,
      body: { tenant_ids: ['tnt_missing'] },
    });
    assert.equal(missing.status, 404);

    const listed = await call(url, 'GET', '/settings/presets?q=audit', { token: admin1 });
    assert.equal(listed.status, 200);
    assert.equal(listed.json.total, 1);

    const removed = await call(url, 'DELETE', `/settings/presets/${created.json.id}`, { token: PLATFORM });
    assert.equal(removed.status, 204);
    assert.equal(app.settings.getTenant(t1.id).retention_days, 365);
  });
});

test('schedules run due entries in order, support cancel and skip missing tenants', async () => {
  let now = new Date('2026-06-01T08:00:00Z');
  const tokenAt = (claims) => signToken(claims, SECRET, { now: now.getTime(), ttlSeconds: 86400 });
  await withApp(
    async ({ url, app }) => {
      const tenant = seedTenant(app);
      const gone = seedTenant(app, { name: 'Temp' });
      const admin = tokenAt({ sub: 'usr_a', tenant: tenant.id, roles: ['admin'] });
      const platform = tokenAt({ sub: 'usr_ops', tenant: '', roles: ['platform'] });

      const first = await call(url, 'POST', `/tenants/${tenant.id}/settings/schedules`, {
        token: admin,
        body: {
          patch: { retention_days: 60 },
          effective_at: '2026-06-01T10:00:00Z',
          reason: 'june-step-1',
        },
      });
      assert.equal(first.status, 201);

      const second = await call(url, 'POST', `/tenants/${tenant.id}/settings/schedules`, {
        token: admin,
        body: {
          patch: { retention_days: 90 },
          effective_at: '2026-06-01T11:00:00Z',
          reason: 'june-step-2',
        },
      });
      assert.equal(second.status, 201);

      const cancelled = await call(url, 'POST', `/tenants/${tenant.id}/settings/schedules`, {
        token: admin,
        body: { patch: { digest: 'never' }, effective_at: '2026-06-01T09:00:00Z' },
      });
      const cancelRes = await call(url, 'DELETE', `/settings/schedules/${cancelled.json.id}`, {
        token: admin,
      });
      assert.equal(cancelRes.status, 200);
      assert.equal(cancelRes.json.status, 'cancelled');

      const cancelAgain = await call(url, 'DELETE', `/settings/schedules/${cancelled.json.id}`, {
        token: admin,
      });
      assert.equal(cancelAgain.status, 409);

      const orphan = app.schedules.schedule(gone.id, { digest: 'daily' }, {
        effective_at: '2026-06-01T09:30:00Z',
      });
      app.tenants.remove(gone.id);

      const past = await call(url, 'POST', `/tenants/${tenant.id}/settings/schedules`, {
        token: admin,
        body: { patch: { digest: 'daily' }, effective_at: '2026-05-01T00:00:00Z' },
      });
      assert.equal(past.status, 400);

      now = new Date('2026-06-01T12:00:00Z');
      const run = await call(url, 'POST', '/settings/schedules/run', { token: platform });
      assert.equal(run.status, 200);
      assert.equal(run.json.applied, 2);
      assert.equal(run.json.skipped, 1);
      assert.equal(app.settings.getTenant(tenant.id).retention_days, 90);
      assert.equal(app.settings.getTenant(tenant.id).digest, 'weekly');
      assert.equal(app.schedules.get(orphan.id).status, 'skipped');
    },
    { clock: () => now },
  );
});

test('history, presets and schedule routes enforce tenant roles', async () => {
  await withApp(async ({ url, app }) => {
    const mine = seedTenant(app, { name: 'Mine' });
    const other = seedTenant(app, { name: 'Other' });
    const member = tokenFor({ sub: 'usr_m', tenant: mine.id, roles: ['member'] });
    const admin = tokenFor({ sub: 'usr_a', tenant: mine.id, roles: ['admin'] });

    assert.equal((await call(url, 'GET', `/tenants/${other.id}/settings/revisions`, { token: admin })).status, 403);
    assert.equal((await call(url, 'POST', '/settings/presets', {
      token: admin,
      body: { name: 'Nope', patch: { digest: 'daily' } },
    })).status, 403);
    assert.equal((await call(url, 'GET', `/tenants/${mine.id}/settings/schedules`, { token: member })).status, 403);
    assert.equal((await call(url, 'POST', '/settings/schedules/run', { token: admin })).status, 403);
  });
});
