import { invalidField, unauthorized } from '../http/errors.js';
import { readJson, requireFields } from '../http/request.js';
import { created, json, noContent } from '../http/response.js';
import { assertCan, assertPlatform, principalFromHeaders } from '../auth/principal.js';

export function historyRoutes(router, { revisions, presets, schedules, secret, clock }) {
  const principalOf = (ctx) => {
    const principal = principalFromHeaders(ctx.headers, secret, { now: clock().getTime() });
    if (!principal) throw unauthorized();
    return principal;
  };

  router.get('/tenants/:id/settings/revisions', async (ctx) => {
    assertCan(principalOf(ctx), 'read', ctx.params.id);
    json(ctx.res, 200, revisions.list(ctx.params.id, ctx.query));
  });
  router.get('/tenants/:id/settings/revisions/:version', async (ctx) => {
    assertCan(principalOf(ctx), 'read', ctx.params.id);
    json(ctx.res, 200, revisions.get(ctx.params.id, ctx.params.version));
  });
  router.get('/tenants/:id/settings/diff', async (ctx) => {
    assertCan(principalOf(ctx), 'read', ctx.params.id);
    if (ctx.query.from === undefined || ctx.query.to === undefined) {
      throw invalidField('query', 'from and to revision versions are required');
    }
    json(ctx.res, 200, revisions.diff(ctx.params.id, ctx.query.from, ctx.query.to));
  });
  router.post('/tenants/:id/settings/revisions/:version/rollback', async (ctx) => {
    const p = principalOf(ctx);
    assertCan(p, 'admin', ctx.params.id);
    json(ctx.res, 200, revisions.rollback(ctx.params.id, ctx.params.version, { actor: p.id || 'unknown' }));
  });
  router.get('/tenants/:id/settings/export', async (ctx) => {
    assertCan(principalOf(ctx), 'read', ctx.params.id);
    json(ctx.res, 200, revisions.exportBundle(ctx.params.id));
  });

  router.get('/settings/presets', async (ctx) => {
    principalOf(ctx);
    json(ctx.res, 200, presets.list(ctx.query));
  });
  router.post('/settings/presets', async (ctx) => {
    const p = assertPlatform(principalOf(ctx));
    const preset = presets.create(requireFields(await readJson(ctx.req), ['name', 'patch']), p.id || 'platform');
    created(ctx.res, preset, `/settings/presets/${preset.id}`);
  });
  router.get('/settings/presets/:id', async (ctx) => {
    principalOf(ctx);
    json(ctx.res, 200, presets.get(ctx.params.id));
  });
  router.put('/settings/presets/:id', async (ctx) => {
    assertPlatform(principalOf(ctx));
    json(ctx.res, 200, presets.update(ctx.params.id, await readJson(ctx.req)));
  });
  router.delete('/settings/presets/:id', async (ctx) => {
    assertPlatform(principalOf(ctx));
    presets.remove(ctx.params.id);
    noContent(ctx.res);
  });
  router.post('/settings/presets/:id/preview', async (ctx) => {
    const p = principalOf(ctx);
    const body = requireFields(await readJson(ctx.req), ['tenant_id']);
    assertCan(p, 'read', body.tenant_id);
    json(ctx.res, 200, presets.preview(ctx.params.id, body.tenant_id));
  });
  router.post('/settings/presets/:id/apply', async (ctx) => {
    const p = principalOf(ctx);
    const body = requireFields(await readJson(ctx.req), ['tenant_id']);
    assertCan(p, 'admin', body.tenant_id);
    json(ctx.res, 200, presets.apply(ctx.params.id, body.tenant_id, { actor: p.id || 'unknown' }));
  });
  router.post('/settings/presets/:id/apply-many', async (ctx) => {
    const p = assertPlatform(principalOf(ctx));
    const body = requireFields(await readJson(ctx.req), ['tenant_ids']);
    json(ctx.res, 200, await presets.applyMany(ctx.params.id, body.tenant_ids, { actor: p.id || 'platform' }));
  });

  router.get('/tenants/:id/settings/schedules', async (ctx) => {
    assertCan(principalOf(ctx), 'admin', ctx.params.id);
    json(ctx.res, 200, schedules.list({ ...ctx.query, tenant_id: ctx.params.id }));
  });
  router.post('/tenants/:id/settings/schedules', async (ctx) => {
    const p = principalOf(ctx);
    assertCan(p, 'admin', ctx.params.id);
    const body = requireFields(await readJson(ctx.req), ['patch', 'effective_at']);
    const entry = schedules.schedule(ctx.params.id, body.patch, { effective_at: body.effective_at, reason: body.reason, actor: p.id || 'unknown' });
    created(ctx.res, entry, `/settings/schedules/${entry.id}`);
  });
  router.delete('/settings/schedules/:id', async (ctx) => {
    const p = principalOf(ctx);
    const existing = schedules.get(ctx.params.id);
    assertCan(p, 'admin', existing.tenant_id);
    json(ctx.res, 200, schedules.cancel(existing.id, p.id || 'unknown'));
  });
  router.post('/settings/schedules/run', async (ctx) => {
    assertPlatform(principalOf(ctx));
    const body = await readJson(ctx.req).catch(() => ({}));
    json(ctx.res, 200, schedules.runDue(body.at));
  });
}
