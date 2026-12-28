import { json } from '../http/response.js';
import { queryBool, readJson } from '../http/request.js';
import { requireAdmin, requireRead } from '../auth/principal.js';

export function privacyRoutes(router, services) {
  const { erasure, suppressions } = services;

  router.get('/v1/erasure', async (ctx) => {
    const tenant = requireRead(ctx).tenant;
    const items = erasure.list(tenant, { status: ctx.query.status, user: ctx.query.user });
    json(ctx.res, 200, { items, summary: erasure.stats(tenant) });
  });

  router.post('/v1/erasure', async (ctx) => {
    const principal = requireAdmin(ctx);
    const body = await readJson(ctx.req, { limit: services.maxBodyBytes });
    const submitted = erasure.submit(principal.tenant, body, { actor: principal.key, enqueue: body.enqueue === true });
    if (body.dry_run === true) {
      json(ctx.res, 200, submitted);
      return;
    }
    if (body.run === true) {
      json(ctx.res, 200, erasure.run(principal.tenant, submitted.id, { actor: principal.key }));
      return;
    }
    json(ctx.res, 201, submitted);
  });

  router.get('/v1/erasure/:id', async (ctx) => {
    const tenant = requireRead(ctx).tenant;
    json(ctx.res, 200, erasure.get(tenant, ctx.params.id));
  });

  router.post('/v1/erasure/:id/run', async (ctx) => {
    const principal = requireAdmin(ctx);
    const body = await readJson(ctx.req, { limit: services.maxBodyBytes });
    json(ctx.res, 200, erasure.run(principal.tenant, ctx.params.id, { dry_run: body.dry_run === true, actor: principal.key }));
  });

  router.post('/v1/erasure/:id/cancel', async (ctx) => {
    const principal = requireAdmin(ctx);
    json(ctx.res, 200, erasure.cancel(principal.tenant, ctx.params.id, { actor: principal.key }));
  });

  router.get('/v1/suppressions', async (ctx) => {
    const tenant = requireRead(ctx).tenant;
    const includeExpired = queryBool(ctx.query, 'include_expired', false);
    json(ctx.res, 200, { items: suppressions.list(tenant, { include_expired: includeExpired }), stats: suppressions.stats(tenant) });
  });

  router.post('/v1/suppressions', async (ctx) => {
    const tenant = requireAdmin(ctx).tenant;
    const body = await readJson(ctx.req, { limit: services.maxBodyBytes });
    json(ctx.res, 201, suppressions.add(tenant, body.user, {
      reason: body.reason,
      expires_at: body.expires_at,
      ttl_days: body.ttl_days,
    }));
  });

  router.delete('/v1/suppressions/:user', async (ctx) => {
    const tenant = requireAdmin(ctx).tenant;
    json(ctx.res, 200, { removed: suppressions.remove(tenant, ctx.params.user) });
  });
}
