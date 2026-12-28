import test from 'node:test';
import assert from 'node:assert/strict';
import { appWithoutServer, withApp, tempRoots, cleanup, call, authHeaders } from './helpers.js';
import { validateRelease, summarizeValidation } from '../src/domain/release-validator.js';

function createClock(start = '2026-06-01T10:00:00.000Z') {
  let now = new Date(start).getTime();
  const clock = () => new Date(now);
  clock.advanceMinutes = (minutes) => {
    now += minutes * 60_000;
  };
  return clock;
}

async function withDomainApp(options, run) {
  const roots = await tempRoots();
  try {
    const app = appWithoutServer({
      mediaRoot: roots.media,
      templateRoot: roots.templates,
      pluginRoot: roots.plugins,
      exportRoot: roots.exports,
      ...options,
    });
    return await run(app);
  } finally {
    await cleanup(roots);
  }
}

test('releases group entries, validate, publish and rollback', async () => {
  const clock = createClock();
  await withDomainApp({ clock }, async (app) => {
    const article = app.schemas.get('article');
    const first = app.entries.create(article, {
      values: { title: 'Opening note', body: 'First draft body.', topic: 'news' },
    });
    const second = app.entries.create(article, {
      values: { title: 'Closing note', body: 'Second draft body.', topic: 'guide' },
    });

    const release = app.releases.create({
      name: 'June Launch',
      description: 'Summer editorial package',
      entries: [
        { entry_id: first.id, staged_values: { body: 'Updated launch copy.' }, note: 'copy edit' },
        { entry_id: second.id },
      ],
    });
    assert.equal(release.slug, 'june-launch');
    assert.equal(release.status, 'draft');
    assert.equal(release.entries.length, 2);

    const report = validateRelease(app.releases.get(release.id), {
      entries: app.entries,
      schemas: app.schemas,
      locales: app.locales,
      clock,
    });
    assert.equal(report.ok, true);
    assert.equal(summarizeValidation(report).issue_count, 0);

    const published = await app.releasePublisher.publish(release.id, { actor: 'editor_1' });
    assert.equal(published.release.status, 'published');
    assert.equal(published.published.length, 2);
    assert.equal(app.entries.get(first.id).status, 'published');
    assert.equal(app.entries.get(first.id).values.body, 'Updated launch copy.');
    assert.equal(app.search.search('launch').total, 1);

    const rolledBack = await app.releasePublisher.rollback(release.id, { actor: 'admin_1' });
    assert.equal(rolledBack.release.status, 'rolled_back');
    assert.equal(app.entries.get(first.id).status, 'draft');
    assert.equal(app.entries.get(first.id).values.body, 'First draft body.');
    assert.equal(app.search.search('launch').total, 0);
  });
});

test('a release detects a live edit before publishing', async () => {
  const clock = createClock();
  await withDomainApp({ clock }, async (app) => {
    const article = app.schemas.get('article');
    const entry = app.entries.create(article, {
      values: { title: 'Roadmap post', body: 'Initial roadmap.', topic: 'news' },
    });
    const release = app.releases.create({ name: 'Q3 Release', entries: [entry.id] });

    app.entries.update(entry.id, article, { values: { body: 'Live hotfix.' } });

    const report = validateRelease(app.releases.get(release.id), {
      entries: app.entries,
      schemas: app.schemas,
      locales: app.locales,
      clock,
    });
    assert.equal(report.ok, false);
    assert.ok(report.issues.some((issue) => issue.code === 'version_conflict'));
  });
});

test('validation rejects explicit duplicate slugs and respects locales', async () => {
  const clock = createClock();
  await withDomainApp({ clock }, async (app) => {
    const article = app.schemas.get('article');
    const enOne = app.entries.create(article, {
      values: { title: 'Local story', body: 'English body.', topic: 'news' },
    }, { locale: 'en' });
    const enTwo = app.entries.create(article, {
      values: { title: 'Second story', body: 'Another body.', topic: 'news' },
    }, { locale: 'en' });
    const esOne = app.entries.create(article, {
      values: { title: 'Local story', body: 'Spanish body.', topic: 'news' },
    }, { locale: 'es' });

    const sameLocale = app.releases.create({
      name: 'Slug clash',
      entries: [{ entry_id: enOne.id, staged_values: { slug: enTwo.slug } }],
    });
    const badReport = validateRelease(sameLocale, {
      entries: app.entries,
      schemas: app.schemas,
      locales: app.locales,
      clock,
    });
    assert.equal(badReport.ok, false);
    assert.ok(badReport.issues.some((issue) => issue.code === 'duplicate_slug'));

    const crossLocale = app.releases.create({
      name: 'Cross locale',
      entries: [esOne.id],
    });
    const okReport = validateRelease(crossLocale, {
      entries: app.entries,
      schemas: app.schemas,
      locales: app.locales,
      clock,
    });
    assert.equal(okReport.ok, true);
  });
});

test('scheduling respects blackout windows and runs due releases', async () => {
  const clock = createClock('2026-06-01T10:00:00.000Z');
  await withDomainApp({
    clock,
    blackoutWindows: [{ from: '2026-06-05T00:00:00.000Z', to: '2026-06-06T23:59:59.000Z' }],
  }, async (app) => {
    const article = app.schemas.get('article');
    const entry = app.entries.create(article, {
      values: { title: 'Scheduled piece', body: 'Waiting for slot.', topic: 'guide' },
    });
    const release = app.releases.create({ name: 'Timed drop', entries: [entry.id] });

    assert.throws(
      () => app.releases.schedule(release.id, '2026-06-05T12:00:00.000Z'),
      (error) => error.code === 'blackout_window',
    );

    const scheduled = app.releases.schedule(release.id, '2026-06-01T11:00:00.000Z');
    assert.equal(scheduled.status, 'scheduled');
    assert.equal(app.releases.due(clock()).length, 0);

    clock.advanceMinutes(60);
    assert.equal(app.releases.due(clock()).length, 1);
    const run = await app.releasePublisher.runDue(clock(), { actor: 'scheduler' });
    assert.equal(run.published.length, 1);
    assert.equal(run.failed.length, 0);
    assert.equal(app.entries.get(entry.id).status, 'published');
  });
});

test('publishing a release with an archived entry fails cleanly', async () => {
  const clock = createClock();
  await withDomainApp({ clock }, async (app) => {
    const article = app.schemas.get('article');
    const entry = app.entries.create(article, {
      values: { title: 'Archived item', body: 'Old copy.', topic: 'news' },
    });
    const release = app.releases.create({ name: 'Single fail', entries: [entry.id] });
    app.workflow.archive(entry.id);

    await assert.rejects(
      () => app.releasePublisher.publish(release.id),
      (error) => error.code === 'invalid_transition',
    );
    assert.equal(app.releases.get(release.id).status, 'failed');
    assert.equal(app.entries.get(entry.id).status, 'archived');
  });
});

test('an entry cannot join two active releases and cancel frees it', async () => {
  const clock = createClock();
  await withDomainApp({ clock }, async (app) => {
    const article = app.schemas.get('article');
    const entry = app.entries.create(article, {
      values: { title: 'Exclusive item', body: 'Body.', topic: 'news' },
    });
    const first = app.releases.create({ name: 'First release', entries: [entry.id] });
    const second = app.releases.create({ name: 'Second release' });

    assert.throws(
      () => app.releases.addEntry(second.id, entry.id),
      (error) => error.code === 'entry_in_release',
    );

    app.releases.cancel(first.id, { reason: 'superseded' });
    const added = app.releases.addEntry(second.id, entry.id, { staged_values: { author: 'Sam' } });
    assert.equal(added.entries.length, 1);
  });
});

test('releases work over http with role enforcement', async () => {
  const started = await withApp();
  try {
    const entry = await call(started.url, '/entries', {
      method: 'POST',
      headers: authHeaders(['editor']),
      body: JSON.stringify({
        type: 'article',
        values: { title: 'Http release article', body: 'Release copy.', topic: 'news' },
      }),
    });
    assert.equal(entry.status, 201);

    const created = await call(started.url, '/releases', {
      method: 'POST',
      headers: authHeaders(['editor']),
      body: JSON.stringify({ name: 'API Release' }),
    });
    assert.equal(created.status, 201);

    const attached = await call(started.url, `/releases/${created.body.id}/entries`, {
      method: 'POST',
      headers: authHeaders(['editor']),
      body: JSON.stringify({ entry_id: entry.body.id, staged_values: { author: 'Alex' } }),
    });
    assert.equal(attached.status, 200);
    assert.equal(attached.body.entry_count, 1);

    const validated = await call(started.url, `/releases/${created.body.id}/validate`, {
      method: 'POST',
      headers: authHeaders(['editor']),
      body: '{}',
    });
    assert.equal(validated.status, 200);
    assert.equal(validated.body.ok, true);

    const viewerPublish = await call(started.url, `/releases/${created.body.id}/publish`, {
      method: 'POST',
      headers: authHeaders(['viewer']),
      body: '{}',
    });
    assert.equal(viewerPublish.status, 403);

    const published = await call(started.url, `/releases/${created.body.id}/publish`, {
      method: 'POST',
      headers: authHeaders(['editor']),
      body: '{}',
    });
    assert.equal(published.status, 200);
    assert.equal(published.body.release.status, 'published');

    const editorRollback = await call(started.url, `/releases/${created.body.id}/rollback`, {
      method: 'POST',
      headers: authHeaders(['editor']),
      body: '{}',
    });
    assert.equal(editorRollback.status, 403);

    const rolledBack = await call(started.url, `/releases/${created.body.id}/rollback`, {
      method: 'POST',
      headers: authHeaders(['admin']),
      body: '{}',
    });
    assert.equal(rolledBack.status, 200);
    assert.equal(rolledBack.body.release.status, 'rolled_back');

    const listed = await call(started.url, '/releases?status=rolled_back', {
      headers: authHeaders(['viewer']),
    });
    assert.equal(listed.status, 200);
    assert.equal(listed.body.total, 1);
  } finally {
    await started.stop();
  }
});
