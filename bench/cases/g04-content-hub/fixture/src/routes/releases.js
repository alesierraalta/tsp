import { json } from '../http/response.js';
import { queryInt, readJson } from '../http/request.js';
import { requireAdmin, requireRead, requireWrite } from '../auth/principal.js';
import { paginate } from '../util/collections.js';
import { releaseView } from '../domain/releases.js';
import { validateRelease, summarizeValidation } from '../domain/release-validator.js';

export function releaseRoutes(router, services) {
  const { releases, releasePublisher, entries, schemas, locales, clock } = services;

  router.get('/releases', async (ctx) => {
    requireRead(ctx);
    const page = paginate(releases.list({ status: ctx.query.status }), { limit: queryInt(ctx.query, 'limit', 20), offset: queryInt(ctx.query, 'offset', 0) });
    json(ctx.res, 200, { items: page.items.map(releaseView), total: page.total, limit: page.limit, offset: page.offset, has_more: page.has_more });
  });

  router.get('/releases/due', async (ctx) => {
    requireRead(ctx);
    json(ctx.res, 200, { items: releases.due(ctx.query.at ?? clock()).map(releaseView) });
  });

  router.post('/releases/run-due', async (ctx) => {
    const principal = requireAdmin(ctx);
    const body = await readJson(ctx.req, { limit: services.maxBodyBytes });
    const result = await releasePublisher.runDue(body.at ?? clock(), { actor: principal.id, principal });
    json(ctx.res, 200, { published: result.published.map(releaseView), failed: result.failed });
  });

  router.post('/releases', async (ctx) => {
    const principal = requireWrite(ctx);
    const body = await readJson(ctx.req, { limit: services.maxBodyBytes });
    json(ctx.res, 201, releaseView(releases.create(body, { actor: principal.id })));
  });

  router.get('/releases/:id', async (ctx) => {
    requireRead(ctx);
    json(ctx.res, 200, releaseView(releases.get(ctx.params.id)));
  });

  router.patch('/releases/:id', async (ctx) => {
    requireWrite(ctx);
    const body = await readJson(ctx.req, { limit: services.maxBodyBytes });
    json(ctx.res, 200, releaseView(releases.update(ctx.params.id, body)));
  });

  router.post('/releases/:id/entries', async (ctx) => {
    requireWrite(ctx);
    const body = await readJson(ctx.req, { limit: services.maxBodyBytes });
    json(ctx.res, 200, releaseView(releases.addEntry(ctx.params.id, body.entry_id, { staged_values: body.staged_values, note: body.note })));
  });

  router.delete('/releases/:id/entries/:entryId', async (ctx) => {
    requireWrite(ctx);
    json(ctx.res, 200, releaseView(releases.removeEntry(ctx.params.id, ctx.params.entryId)));
  });

  router.post('/releases/:id/validate', async (ctx) => {
    requireWrite(ctx);
    const report = validateRelease(releases.get(ctx.params.id), { entries, schemas, locales, clock, blackoutWindows: releases.blackoutWindows() });
    json(ctx.res, 200, { ...report, summary: summarizeValidation(report) });
  });

  router.post('/releases/:id/schedule', async (ctx) => {
    requireWrite(ctx);
    const body = await readJson(ctx.req, { limit: services.maxBodyBytes });
    json(ctx.res, 200, releaseView(releases.schedule(ctx.params.id, body.publish_at)));
  });

  router.post('/releases/:id/cancel', async (ctx) => {
    requireWrite(ctx);
    const body = await readJson(ctx.req, { limit: services.maxBodyBytes });
    json(ctx.res, 200, releaseView(releases.cancel(ctx.params.id, { reason: body.reason })));
  });

  router.post('/releases/:id/publish', async (ctx) => {
    const principal = requireWrite(ctx);
    const body = await readJson(ctx.req, { limit: services.maxBodyBytes });
    const result = await releasePublisher.publish(ctx.params.id, { actor: principal.id, principal, force: body.force === true });
    json(ctx.res, 200, { release: releaseView(result.release), published_ids: result.published.map((entry) => entry.id) });
  });

  router.post('/releases/:id/rollback', async (ctx) => {
    const principal = requireAdmin(ctx);
    const result = await releasePublisher.rollback(ctx.params.id, { actor: principal.id, principal });
    json(ctx.res, 200, { release: releaseView(result.release), restored_ids: result.restored.map((entry) => entry.id) });
  });
}
