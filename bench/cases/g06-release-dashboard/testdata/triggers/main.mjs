import { pathToFileURL } from 'node:url';
import { resolve } from 'node:path';

const target = resolve(process.cwd(), process.argv[2] ?? 'fixture');
const which = process.argv[3] ?? 'D1';
const load = (rel) => import(pathToFileURL(`${target}/${rel}`).href);

const FIXED_NOW = new Date('2026-02-10T12:00:00.000Z');
const clock = () => FIXED_NOW;

async function runD1() {
  const { startApp } = await load('src/server.js');
  const started = await startApp({ clock, logLevel: 'silent' });
  try {
    const key = started.app.keys.issue('acme', { scopes: ['releases:write'], label: 'releaser' });
    const headers = { 'x-api-key': key.secret, 'content-type': 'application/json' };
    const post = async (path, body) => {
      const res = await fetch(`${started.url}${path}`, { method: 'POST', headers, body: JSON.stringify(body) });
      return { status: res.status, body: await res.json() };
    };
    const r1 = await post('/releases', { version: '1.0.0', service: 'alpha', environment: 'staging' });
    const r2 = await post('/releases', { version: '1.0.0', service: 'beta', environment: 'staging' });
    const train = await post('/trains', {
      name: 'Conflict train',
      environment: 'staging',
      cut_at: '2026-02-10T10:00:00.000Z',
      ship_at: '2026-02-10T14:00:00.000Z',
      bake_minutes: 0,
    });
    await post(`/trains/${train.body.id}/releases`, { release: r1.body.id });
    await post(`/trains/${train.body.id}/releases`, { release: r2.body.id });
    await post(`/trains/${train.body.id}/advance`, {});
    await post(`/trains/${train.body.id}/advance`, {});
    await post('/deployments', { release: r2.body.id });
    const before = started.app.deployments.list().length;
    const ship = await post(`/trains/${train.body.id}/advance`, {});
    const after = started.app.deployments.list().length;
    const current = started.app.trains.get(train.body.id, 'acme');
    console.log(`D1 ship with active conflict: status=${ship.status} train=${current.status} started=${after - before}`);
  } finally {
    await started.close();
  }
}

async function runD2() {
  const { TrainBook, evaluateTrainReadiness } = await load('src/domain/trains.js');
  const { ReleaseBook } = await load('src/domain/releases.js');
  const { IncidentBook } = await load('src/domain/incidents.js');
  const { FreezeCalendar } = await load('src/domain/freeze.js');
  const { PolicyBook } = await load('src/domain/policies.js');
  const releases = new ReleaseBook({ clock });
  const incidents = new IncidentBook({ clock });
  const freezes = new FreezeCalendar({ clock });
  const policies = new PolicyBook({});
  const trains = new TrainBook({ clock });
  const rel = releases.create({ id: 'rel_1', tenant: 'acme', service: 'checkout', version: '2.0.0', environment: 'production' });
  const train = trains.create({
    id: 'trn_1',
    tenant: 'acme',
    name: 'Future prod train',
    environment: 'production',
    cut_at: '2026-02-10T10:00:00.000Z',
    ship_at: '2026-02-12T10:00:00.000Z',
    bake_minutes: 60,
  });
  trains.attach(train.id, rel, { tenant: 'acme' });
  freezes.add({
    id: 'frz_future',
    environment: 'production',
    from: '2026-02-12T00:00:00.000Z',
    to: '2026-02-13T00:00:00.000Z',
    reason: 'audit',
  });
  const readiness = evaluateTrainReadiness(trains.get(train.id, 'acme'), [rel], { freezes, incidents, policies, clock, role: 'approver' });
  console.log(`D2 readiness with freeze at ship_at: state=${readiness.state} ready=${readiness.ready} blockers=${JSON.stringify(readiness.blockers.map((b) => b.code))}`);
}

async function runD3() {
  const { trainLink } = await load('src/views/trains.js');
  const rendered = trainLink({ id: 'trn_fixed', name: 'Q1 "Payments" cut' });
  console.log(`D3 trainLink quoted name: ${rendered}`);
}

if (which === 'D1') await runD1();
else if (which === 'D2') await runD2();
else if (which === 'D3') await runD3();
else throw new Error(`unknown trigger ${which}`);
