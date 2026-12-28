import { clone } from '../util/json.js';
import { badRequest, conflict } from '../util/errors.js';
import { runInTransaction } from '../store/transactions.js';
import { assertReleaseTransition } from './releases.js';

/**
 * Publishes and rolls back content releases atomically across the store,
 * search index, and revision log.
 */
export class ReleasePublisher {
  constructor(options = {}) {
    this.store = options.store;
    this.releases = options.releases;
    this.entries = options.entries;
    this.workflow = options.workflow;
    this.schemas = options.schemas;
    this.revisions = options.revisions;
    this.bus = options.bus;
    this.clock = options.clock ?? (() => new Date());
  }

  snapshotEntry(entry) {
    return {
      entry_id: entry.id, type: entry.type, locale: entry.locale, version: entry.version,
      status: entry.status, slug: entry.slug, values: clone(entry.values),
      created_at: entry.created_at, updated_at: entry.updated_at, published_at: entry.published_at,
    };
  }

  async publishMember(member, options = {}) {
    const current = this.entries.get(member.entry_id);
    const schema = this.schemas.get(current.type);
    const prior = this.snapshotEntry(current);
    if (current.version !== member.base_version && options.force !== true) {
      throw conflict('version_conflict', `entry ${current.slug} changed from version ${member.base_version} to ${current.version}`);
    }
    const staged = member.staged_values ?? {};
    if (Object.keys(staged).length > 0) {
      this.entries.update(current.id, schema, { values: staged }, { actor: options.actor ?? 'release' });
    }
    const published = this.workflow.publish(schema, current.id, { actor: options.actor ?? 'release', force: options.force === true });
    return { prior, published };
  }

  async publish(releaseId, options = {}) {
    const release = this.releases.get(releaseId);
    assertReleaseTransition(release.status, 'published');
    if (release.entries.length === 0) throw badRequest('empty_release', 'release contains no entries');
    for (const member of release.entries) this.releases.assertEntryAvailable(member.entry_id, release.id);
    if (this.bus) await this.bus.emit('release.beforePublish', { release, principal: options.principal });

    const priorStates = [];
    const publishedEntries = [];
    const revisionSnapshot = this.revisions ? this.revisions.rows.slice() : null;
    try {
      await runInTransaction(this.store, async () => {
        for (const member of release.entries) {
          const outcome = await this.publishMember(member, options);
          priorStates.push(outcome.prior);
          publishedEntries.push(outcome.published);
        }
        this.releases.setStatusRecord(release.id, {
          status: 'published', published_at: new Date(this.clock()).toISOString(), last_error: null, prior_states: priorStates,
        });
      });
    } catch (error) {
      if (this.revisions && revisionSnapshot) this.revisions.rows = revisionSnapshot;
      this.releases.setStatusRecord(release.id, { status: 'failed', last_error: error.message });
      throw error;
    }

    if (this.bus) {
      for (const entry of publishedEntries) {
        await this.bus.emit('entry.afterPublish', { entry, principal: options.principal, release_id: release.id });
      }
    }
    const finished = this.releases.get(release.id);
    if (this.bus) await this.bus.emit('release.afterPublish', { release: finished, published: publishedEntries, principal: options.principal });
    return { release: finished, published: publishedEntries };
  }

  async rollback(releaseId, options = {}) {
    const release = this.releases.get(releaseId);
    assertReleaseTransition(release.status, 'rolled_back');
    if (!Array.isArray(release.prior_states) || release.prior_states.length === 0) {
      throw conflict('no_rollback_snapshot', `release ${release.slug} has no snapshot to restore`);
    }

    const restoredEntries = [];
    const revisionEvents = [];
    const at = new Date(this.clock()).toISOString();
    await runInTransaction(this.store, async () => {
      for (const prior of release.prior_states) {
        const schema = this.schemas.get(prior.type);
        const current = this.store.get('entries', prior.entry_id);
        this.entries.assertSlugFree(schema, prior.slug, prior.locale, prior.entry_id);
        const restored = {
          id: prior.entry_id, type: prior.type, locale: prior.locale, status: prior.status,
          version: (current?.version ?? prior.version) + 1, slug: prior.slug, values: clone(prior.values),
          created_at: prior.created_at, updated_at: at, published_at: prior.published_at,
        };
        this.store.upsert('entries', prior.entry_id, restored);
        restoredEntries.push(restored);
        revisionEvents.push({ collection: 'entries', id: prior.entry_id, action: 'release:rollback', before: current, after: restored, actor: options.actor ?? 'release' });
      }
      this.releases.setStatusRecord(release.id, { status: 'rolled_back', rolled_back_at: at });
    });

    for (const event of revisionEvents) this.revisions?.record(event);
    if (this.bus) {
      for (const entry of restoredEntries) await this.bus.emit('entry.afterUpdate', { entry, principal: options.principal, release_id: release.id });
    }
    const finished = this.releases.get(release.id);
    if (this.bus) await this.bus.emit('release.afterRollback', { release: finished, restored: restoredEntries, principal: options.principal });
    return { release: finished, restored: restoredEntries };
  }

  async runDue(at = this.clock(), options = {}) {
    const published = [];
    const failed = [];
    for (const release of this.releases.due(at)) {
      try {
        published.push((await this.publish(release.id, options)).release);
      } catch (error) {
        failed.push({ id: release.id, slug: release.slug, error: error.message });
      }
    }
    return { published, failed };
  }
}
