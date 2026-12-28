import { invalidField, notFound } from '../http/errors.js';
import { paginate } from '../store/query.js';
import { newId } from '../util/ids.js';
import { nowIso } from '../util/time.js';
import { recordAudit } from './audit.js';
import { changedPaths, cloneValue, diffSettings, isEmptyDiff } from './diff.js';
import { mergeSettings } from './settings.js';

const TABLE = 'settings_revisions';
const present = (row) => ({
  id: row.id, tenant_id: row.tenant_id, version: row.version,
  settings: cloneValue(row.settings), actor: row.actor, reason: row.reason,
  rolled_back_from: row.rolled_back_from ?? null, created_at: row.created_at,
});

function validateSnapshot(snapshot) {
  const candidate = cloneValue(snapshot);
  if (candidate.notifications && candidate.notifications.webhook_url === '') {
    delete candidate.notifications.webhook_url;
  }
  mergeSettings('tenant', {}, candidate);
}

/** Tracks immutable, monotonically numbered revisions of tenant settings. */
export class RevisionService {
  constructor(options = {}) {
    this.store = options.store;
    if (!this.store) throw new TypeError('a revision store is required');
    this.settings = options.settings;
    if (!this.settings) throw new TypeError('a settings service is required');
    this.clock = options.clock ?? (() => new Date());
  }

  tenantRows(tenantId) {
    return this.store.find(TABLE, (row) => row.tenant_id === tenantId).sort((a, b) => b.version - a.version);
  }

  nextVersion(tenantId) {
    const rows = this.tenantRows(tenantId);
    return rows.length === 0 ? 1 : rows[0].version + 1;
  }

  ensureBaseline(tenantId, options = {}) {
    const current = this.settings.getTenant(tenantId);
    const existing = this.tenantRows(tenantId);
    if (existing.length > 0) return present(existing[0]);
    return this.record(tenantId, current, { actor: options.actor ?? 'system', reason: options.reason ?? 'settings.initial' });
  }

  record(tenantId, snapshot, options = {}) {
    this.settings.tenantOf(tenantId);
    return present(this.store.insert(TABLE, {
      id: newId('rev'), tenant_id: tenantId, version: this.nextVersion(tenantId),
      settings: cloneValue(snapshot), actor: String(options.actor ?? 'system'),
      reason: String(options.reason ?? 'settings.update'), rolled_back_from: options.rolled_back_from ?? null,
    }));
  }

  apply(tenantId, patch, options = {}) {
    const validated = mergeSettings('tenant', this.settings.getTenant(tenantId), patch);
    const actor = String(options.actor ?? 'system');
    const reason = String(options.reason ?? 'settings.update');
    this.ensureBaseline(tenantId, { actor, reason: 'settings.initial' });
    this.store.update('tenants', tenantId, (row) => { row.settings = cloneValue(validated); return row; });
    const revision = this.record(tenantId, validated, { actor, reason, rolled_back_from: options.rolled_back_from ?? null });
    recordAudit(this.store, { tenantId, actor, action: options.auditAction ?? 'settings.revision', target: `${tenantId}@v${revision.version}`, at: this.clock() });
    return revision;
  }

  reset(tenantId, options = {}) {
    const actor = String(options.actor ?? 'system');
    this.ensureBaseline(tenantId, { actor, reason: 'settings.initial' });
    const revision = this.record(tenantId, this.settings.resetTenant(tenantId), { actor, reason: String(options.reason ?? 'settings.reset') });
    recordAudit(this.store, { tenantId, actor, action: 'settings.reset', target: `${tenantId}@v${revision.version}`, at: this.clock() });
    return revision;
  }

  list(tenantId, query = {}) {
    this.settings.tenantOf(tenantId);
    const page = paginate(this.tenantRows(tenantId), { limit: query.limit, offset: query.offset });
    return { rows: page.rows.map(present), total: page.total, next: page.next };
  }

  get(tenantId, version) {
    this.settings.tenantOf(tenantId);
    const parsed = Number(version);
    if (!Number.isInteger(parsed) || parsed < 1) throw invalidField('version', 'must be a positive whole number');
    const row = this.store.first(TABLE, (entry) => entry.tenant_id === tenantId && entry.version === parsed);
    if (!row) throw notFound(`revision ${parsed} for tenant ${tenantId}`);
    return present(row);
  }

  latest(tenantId) {
    this.settings.tenantOf(tenantId);
    const rows = this.tenantRows(tenantId);
    return rows.length === 0 ? undefined : present(rows[0]);
  }

  diff(tenantId, fromVersion, toVersion) {
    const from = this.get(tenantId, fromVersion);
    const to = this.get(tenantId, toVersion);
    const changes = diffSettings(from.settings, to.settings);
    return { tenant_id: tenantId, from: from.version, to: to.version, changes, paths: changedPaths(from.settings, to.settings), empty: isEmptyDiff(changes) };
  }

  /** Rolling back to any recorded revision restores that revision's exact settings snapshot and appends a new revision. */
  rollback(tenantId, version, options = {}) {
    const target = this.get(tenantId, version);
    const next = cloneValue(target.settings);
    validateSnapshot(next);
    const actor = String(options.actor ?? 'system');
    const reason = String(options.reason ?? `rollback:v${target.version}`);
    this.store.update('tenants', tenantId, (row) => { row.settings = cloneValue(next); return row; });
    const revision = this.record(tenantId, next, { actor, reason, rolled_back_from: target.version });
    recordAudit(this.store, { tenantId, actor, action: 'settings.rollback', target: `${tenantId}@v${revision.version}`, at: this.clock() });
    return revision;
  }

  prune(tenantId, keep = 20) {
    this.settings.tenantOf(tenantId);
    const parsed = Number(keep);
    if (!Number.isInteger(parsed) || parsed < 1) throw invalidField('keep', 'must be at least 1');
    const rows = this.tenantRows(tenantId);
    const toRemove = rows.slice(parsed);
    for (const row of toRemove) this.store.remove(TABLE, row.id);
    return { tenant_id: tenantId, kept: Math.min(rows.length, parsed), removed: toRemove.length };
  }

  exportBundle(tenantId) {
    const tenant = this.settings.tenantOf(tenantId);
    return {
      format: 'tenant-settings-bundle/v1',
      exported_at: nowIso(this.clock),
      tenant: { id: tenant.id, slug: tenant.slug, name: tenant.name, plan: tenant.plan },
      current: cloneValue(tenant.settings),
      revisions: this.tenantRows(tenantId).reverse().map(present),
    };
  }
}
