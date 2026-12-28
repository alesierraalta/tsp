import { pathToFileURL } from 'node:url';

const root = process.argv[2] ?? 'fixture';
const which = process.argv[3];
const { createApp, seedTenant } = await import(pathToFileURL(`${process.cwd()}/${root}/src/server.js`).href);

const fixedNow = new Date('2026-06-01T08:00:00Z');
const app = createApp({ clock: () => fixedNow });

if (which === 'D1') {
  const tenant = seedTenant(app, { name: 'Acme' });
  app.revisions.apply(tenant.id, { notifications: { webhook_url: 'https://hooks.example.com/a' } });
  try {
    const rev = app.revisions.rollback(tenant.id, 1);
    console.log(`D1 rollback to v1: ok version=${rev.version} webhook_url=${JSON.stringify(rev.settings.notifications.webhook_url)}`);
  } catch (error) {
    console.log(`D1 rollback to v1: error=${error.code} message=${JSON.stringify(error.message)}`);
  }
} else if (which === 'D2') {
  const t1 = seedTenant(app, { name: 'Alpha' });
  app.revisions.ensureBaseline(t1.id);
  const preset = app.presets.create({ name: 'Daily Digest', patch: { digest: 'daily' } });
  let code = 'ok';
  try {
    await app.presets.applyMany(preset.id, [t1.id, 'tnt_missing']);
  } catch (error) {
    code = error.code;
  }
  const digest = app.settings.getTenant(t1.id).digest;
  const revisions = app.revisions.list(t1.id).total;
  console.log(`D2 applyMany [valid, missing]: error=${code} first_digest=${digest} first_revisions=${revisions}`);
} else if (which === 'D3') {
  const tenant = seedTenant(app, { name: 'Tempo' });
  app.schedules.schedule(tenant.id, { retention_days: 60 }, { effective_at: '2026-06-01T14:00:00+05:00' });
  app.schedules.schedule(tenant.id, { retention_days: 90 }, { effective_at: '2026-06-01T10:00:00Z' });
  const result = app.schedules.runDue('2026-06-01T12:00:00Z');
  console.log(`D3 runDue mixed offsets: applied=${result.applied} final_retention_days=${app.settings.getTenant(tenant.id).retention_days}`);
} else {
  throw new Error(`unknown selector: ${which}`);
}
