import path from 'node:path';
import { pathToFileURL } from 'node:url';

const [project, which] = process.argv.slice(2);
const load = (rel) => import(pathToFileURL(path.resolve(project, rel)).href);

const { MemoryStore } = await load('src/store/memory.js');
const { PartitionedStore } = await load('src/store/partitions.js');
const { AuditLog } = await load('src/store/audit.js');
const { DedupeWindow } = await load('src/ingest/dedupe.js');
const { Intake } = await load('src/ingest/intake.js');
const { PlanBook } = await load('src/quota/plans.js');
const { SchemaBook, defaultTypes } = await load('src/ingest/schemas.js');
const { SeriesStore } = await load('src/store/series.js');
const { SuppressionBook } = await load('src/privacy/suppress.js');
const { ErasureService } = await load('src/privacy/executor.js');
const { redactEvent } = await load('src/privacy/redact.js');

if (which === 'D1') {
  const clock = () => new Date('2026-02-10T12:00:00.000Z');
  const store = new MemoryStore({ clock });
  const partitions = new PartitionedStore({ clock });
  const dedupe = new DedupeWindow({ limit: 100 });
  const suppressions = new SuppressionBook({ clock });
  const audit = new AuditLog({ clock });
  const erasure = new ErasureService({ clock, store, partitions, dedupe, suppressions, audit });
  const early = { id: 'evt_early', tenant: 'acme', name: 'page_view', at: '2026-02-09T08:00:00.000Z', context: { user: 'usr_1' } };
  const inside = { id: 'evt_mid', tenant: 'acme', name: 'page_view', at: '2026-02-09T11:00:00.000Z', context: { user: 'usr_1' } };
  store.insert('events', early.id, early);
  store.insert('events', inside.id, inside);
  partitions.addAll('acme', [early, inside]);
  const req = erasure.submit('acme', {
    user: 'usr_1',
    mode: 'delete',
    after: '2026-02-09T10:00:00.000Z',
    before: '2026-02-09T12:00:00.000Z',
    suppress: false,
  });
  const done = erasure.run('acme', req.id);
  const keptStore = store.all('events').map((row) => row.id);
  const keptPart = partitions.partition('acme', '2026-02-09').map((row) => row.id);
  console.log(`D1 intra-day delete [10:00..12:00] -> store=${JSON.stringify(keptStore)} partitions=${JSON.stringify(keptPart)} removed_partitions=${done.result.partitions}`);
}

if (which === 'D2') {
  let now = new Date('2026-02-01T00:00:00.000Z').getTime();
  const clock = () => new Date(now);
  const store = new MemoryStore({ clock });
  const plans = new PlanBook();
  const schemas = new SchemaBook(defaultTypes());
  const dedupe = new DedupeWindow({ limit: 100 });
  const series = new SeriesStore({ clock });
  const suppressions = new SuppressionBook({ clock });
  const intake = new Intake({ store, plans, schemas, dedupe, series, suppressions, clock });
  suppressions.add('acme', 'usr_1', { ttl_days: 7 });
  now = new Date('2026-02-09T00:00:00.000Z').getTime();
  const listed = suppressions.list('acme').length;
  const blocked = suppressions.isSuppressed('acme', 'usr_1');
  const ingested = intake.accept('acme', [{ id: 'evt_after_expiry', name: 'page_view', properties: { path: '/home' }, context: { user: 'usr_1' } }]);
  console.log(`D2 after ttl_days expired (no prune) -> listed=${listed} isSuppressed=${blocked} accepted=${ingested.accepted}`);
}

if (which === 'D3') {
  const clock = () => new Date('2026-02-10T12:00:00.000Z');
  const event = {
    id: 'evt_p1',
    tenant: 'acme',
    name: 'page_view',
    at: '2026-02-09T10:00:00.000Z',
    properties: { path: '/docs' },
    context: { path: '/docs', user: 'usr_42', referrer: 'https://ref.example', session: 'ses_1' },
  };
  const first = redactEvent(event, { pseudonymize: true, clock });
  const second = redactEvent(first, { pseudonymize: true, clock });
  console.log(`D3 double redactEvent(pseudonymize=true) -> first=${first.context.user} second=${second.context.user} same=${first.context.user === second.context.user}`);
}
