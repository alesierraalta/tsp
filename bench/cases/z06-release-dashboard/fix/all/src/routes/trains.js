import { json, created } from '../http/response.js';
import { readJson, pageParams, queryBool } from '../http/request.js';
import { requireRead, requireWrite } from '../auth/principal.js';
import { conflict, notFound } from '../util/errors.js';
import { bakeRemainingMs, describeTrain, evaluateTrainReadiness } from '../domain/trains.js';
import { trainExport, trainSummary } from '../reports/trains.js';
import { trainPage, trainsPage } from '../views/trains.js';
import { deploymentPayload } from '../webhooks/payloads.js';

export function trainRoutes(router, services) {
  const { trains, releases, deployments, incidents, freezes, policies, queue } = services;

  router.get('/trains', async (ctx) => {
    const principal = requireRead(ctx);
    const items = trains.list({ tenant: principal.tenant, environment: ctx.query.environment, status: ctx.query.status, service: ctx.query.service });
    if (ctx.wantsHtml) {
      json(ctx.res, 200, { html: trainsPage(items, { tenant: principal.tenant }), rows: items.length });
      return;
    }
    const page = pageParams(ctx.query);
    json(ctx.res, 200, { items: items.slice(page.offset, page.offset + page.limit).map(describeTrain), total: items.length, summary: trainSummary(items) });
  });

  router.post('/trains', async (ctx) => {
    const principal = requireWrite(ctx);
    const body = await readJson(ctx.req, { limit: services.maxBodyBytes });
    created(ctx.res, describeTrain(trains.create({ ...body, tenant: principal.tenant, created_by: principal.key })));
  });

  router.get('/trains/export', async (ctx) => {
    const principal = requireRead(ctx);
    const items = trains.list({ tenant: principal.tenant, environment: ctx.query.environment, status: ctx.query.status, service: ctx.query.service });
    const exported = trainExport(items, ctx.query.format ?? 'csv', { now: services.clock() });
    json(ctx.res, 200, { manifest: exported.manifest, content_type: exported.content_type, data: exported.text });
  });

  router.get('/trains/:id', async (ctx) => {
    const principal = requireRead(ctx);
    const train = trains.require(ctx.params.id, principal.tenant);
    const attached = train.release_ids.map((id) => releases.get(id)).filter(Boolean);
    const readiness = evaluateTrainReadiness(train, attached, { freezes, incidents, policies, clock: services.clock, role: ctx.query.role ?? 'releaser' });
    if (ctx.wantsHtml) {
      json(ctx.res, 200, { html: trainPage(train, { tenant: principal.tenant, releases: attached, readiness }) });
      return;
    }
    json(ctx.res, 200, {
      train: describeTrain(train),
      releases: attached.map((r) => ({ id: r.id, service: r.service, version: r.version, status: r.status })),
      readiness,
    });
  });

  router.post('/trains/:id/releases', async (ctx) => {
    const principal = requireWrite(ctx);
    const body = await readJson(ctx.req, { limit: services.maxBodyBytes });
    const train = trains.require(ctx.params.id, principal.tenant);
    const release = releases.get(String(body.release ?? ''));
    if (!release || release.tenant !== principal.tenant) throw notFound(`release ${body.release ?? ''}`);
    json(ctx.res, 200, describeTrain(trains.attach(train.id, release, { tenant: principal.tenant })));
  });

  router.delete('/trains/:id/releases/:releaseId', async (ctx) => {
    const principal = requireWrite(ctx);
    json(ctx.res, 200, describeTrain(trains.detach(ctx.params.id, ctx.params.releaseId, { tenant: principal.tenant })));
  });

  router.get('/trains/:id/readiness', async (ctx) => {
    const principal = requireRead(ctx);
    const train = trains.require(ctx.params.id, principal.tenant);
    const attached = train.release_ids.map((id) => releases.get(id)).filter(Boolean);
    json(
      ctx.res,
      200,
      evaluateTrainReadiness(train, attached, { freezes, incidents, policies, clock: services.clock, role: ctx.query.role ?? 'releaser', override: queryBool(ctx.query, 'override', false) }),
    );
  });

  router.post('/trains/:id/advance', async (ctx) => {
    const principal = requireWrite(ctx);
    const body = await readJson(ctx.req, { limit: services.maxBodyBytes });
    const train = trains.require(ctx.params.id, principal.tenant);
    if (train.status === 'baking') {
      const attached = train.release_ids.map((id) => releases.get(id)).filter(Boolean);
      const readiness = evaluateTrainReadiness(train, attached, { freezes, incidents, policies, clock: services.clock, role: body.role ?? 'releaser', override: body.override === true });
      if (!readiness.ready) {
        json(ctx.res, 409, { error: 'train_not_ready', message: readiness.blockers[0]?.message ?? 'train is not ready to ship', blockers: readiness.blockers });
        return;
      }
      if (body.force !== true) {
        const remaining = bakeRemainingMs(train, services.clock());
        if (remaining > 0) throw conflict('bake_incomplete', `train ${train.id} still needs ${Math.ceil(remaining / 60000)} minute(s) of bake time`);
      }
      const active = attached.find((release) => deployments.activeFor(release.service, train.environment));
      if (active) throw conflict('deployment_active', `${active.service} is already deploying to ${train.environment}`);
      const started = [];
      for (const release of attached) {
        const deployment = deployments.start(release, { actor: principal.id });
        queue?.enqueue('notify', deploymentPayload(deployment, { tenant: deployment.tenant }), { priority: 2 });
        started.push(deployment.id);
      }
      const next = trains.advance(train.id, { tenant: principal.tenant, force: body.force === true, actor: principal.key, deployments: started });
      json(ctx.res, 200, describeTrain(next));
      return;
    }
    json(ctx.res, 200, describeTrain(trains.advance(train.id, { tenant: principal.tenant, force: body.force === true, actor: principal.key })));
  });

  router.post('/trains/:id/abort', async (ctx) => {
    const principal = requireWrite(ctx);
    const body = await readJson(ctx.req, { limit: services.maxBodyBytes });
    json(ctx.res, 200, describeTrain(trains.abort(ctx.params.id, { tenant: principal.tenant, reason: body.reason })));
  });
}
