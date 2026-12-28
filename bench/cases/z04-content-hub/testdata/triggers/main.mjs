import { mkdtemp, rm, mkdir } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { pathToFileURL } from 'node:url';

const [project, which] = process.argv.slice(2);
const load = (rel) => import(pathToFileURL(path.resolve(project, rel)).href);
const { createApp } = await load('src/server.js');
const { validateRelease } = await load('src/domain/release-validator.js');

const box = await mkdtemp(path.join(os.tmpdir(), 'g04-probe-'));
const roots = {
  mediaRoot: path.join(box, 'media'),
  templateRoot: path.join(box, 'templates'),
  pluginRoot: path.join(box, 'plugins'),
  exportRoot: path.join(box, 'exports'),
};

try {
  for (const dir of Object.values(roots)) await mkdir(dir, { recursive: true });
  let now = new Date('2026-06-01T10:00:00.000Z').getTime();
  const clock = () => new Date(now);
  const app = createApp({ ...roots, clock });
  const article = app.schemas.get('article');

  if (which === 'D1') {
    const first = app.entries.create(article, {
      values: { title: 'Alpha Draft', body: 'Initial alpha body.', topic: 'news' },
    });
    const second = app.entries.create(article, {
      values: { title: 'Beta Draft', body: 'Initial beta body.', topic: 'news' },
    });
    const release = app.releases.create({
      name: 'Atomic Check',
      entries: [
        { entry_id: first.id, staged_values: { title: 'Alpha Launch Special', body: 'Ready for spring.' } },
        { entry_id: second.id },
      ],
    });
    app.workflow.archive(second.id);
    const revisionsBefore = app.revisions.size();

    let errorCode = 'none';
    try {
      await app.releasePublisher.publish(release.id, { actor: 'editor' });
    } catch (error) {
      errorCode = error.code ?? 'error';
    }
    const status = app.releases.get(release.id).status;
    const title = app.entries.get(first.id).values.title;
    const searchHits = app.search.search('special').total;
    const revisionsAdded = app.revisions.size() - revisionsBefore;
    console.log(
      `D1 publish failed (${errorCode}) -> release_status=${status} entry_title="${title}" search_hits_for_staged=${searchHits} revisions_added=${revisionsAdded}`,
    );
  }

  if (which === 'D2') {
    const first = app.entries.create(article, {
      values: { title: 'Alpha Story', body: 'First body.', topic: 'news' },
    }, { locale: 'en' });
    app.entries.create(article, {
      values: { title: 'Beta Story', body: 'Second body.', topic: 'news' },
    }, { locale: 'en' });
    const release = app.releases.create({
      name: 'Title Rename',
      entries: [{ entry_id: first.id, staged_values: { title: 'Beta Story' } }],
    });
    const report = validateRelease(app.releases.get(release.id), {
      entries: app.entries,
      schemas: app.schemas,
      locales: app.locales,
      clock,
    });
    const codes = report.issues.map((issue) => issue.code).join(',') || 'none';
    console.log(`D2 validate staged title="Beta Story" -> ok=${report.ok} issues=${codes}`);
  }

  if (which === 'D3') {
    const entry = app.entries.create(article, {
      values: { title: 'Spring Note', body: 'Original body.', topic: 'guide' },
    });
    const release = app.releases.create({
      name: 'Restage Check',
      entries: [{ entry_id: entry.id, staged_values: { author: 'Sam' } }],
    });
    app.entries.update(entry.id, article, { values: { body: 'Live hotfix.' } });
    app.releases.addEntry(release.id, entry.id, { staged_values: { author: 'Alex' } });

    const member = app.releases.get(release.id).entries[0];
    const report = validateRelease(app.releases.get(release.id), {
      entries: app.entries,
      schemas: app.schemas,
      locales: app.locales,
      clock,
    });
    const codes = report.issues.map((issue) => issue.code).join(',') || 'none';
    console.log(
      `D3 restage after live edit (v1->v2) -> base_version=${member.base_version} ok=${report.ok} issues=${codes}`,
    );
  }
} finally {
  await rm(box, { recursive: true, force: true });
}
