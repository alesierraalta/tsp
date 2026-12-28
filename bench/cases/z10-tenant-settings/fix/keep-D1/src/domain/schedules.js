import { conflict, invalidField, notFound } from '../http/errors.js';
import { paginate } from '../store/query.js';
import { newId } from '../util/ids.js';
import { isExpired, nowIso, toDate } from '../util/time.js';
import { recordAudit } from './audit.js';
import { cloneValue } from './diff.js';
import { mergeSettings } from './settings.js';

const TABLE = 'settings_schedules';
const present = (row) => ({
  id: row.id, tenant_id: row.tenant_id, patch: cloneValue(row.patch),
  effective_at: row.effective_at, status: row.status, actor: row.actor,
  reason: row.reason, applied_version: row.applied_version ?? null,
  applied_at: row.applied_at ?? null, cancelled_at: row.cancelled_at ?? null,
  created_at: row.created_at,
});

function parseTimestamp(raw, field) {
  if (typeof raw !== 'string' || raw.trim().length === 0) {
    throw invalidField(field, 'must be an ISO-8601 timestamp');
  }
  try {
    return { text: raw.trim(), date: toDate(raw.trim()) };
  } catch {
    throw invalidField(field, 'must be a valid ISO-8601 timestamp');
  }
}

/** Schedules future tenant settings patches and runs due entries in order. */
export class ScheduleService {
  constructor(options = {}) {
    this.store = options.store;
    if (!this.store) throw new TypeError('a schedule store is required');
    this.settings = options.settings;
    if (!this.settings) throw new TypeError('a settings service is required');
    this.revisions = options.revisions;
    if (!this.revisions) throw new TypeError('a revision service is required');
    this.clock = options.clock ?? (() => new Date());
  }

  schedule(tenantId, patch, options = {}) {
    const current = this.settings.getTenant(tenantId);
    if (patch === null || typeof patch !== 'object' || Array.isArray(patch)) {
      throw invalidField('patch', 'must be an object');
    }
    mergeSettings('tenant', current, patch);
    const { text, date } = parseTimestamp(options.effective_at ?? options.effectiveAt, 'effective_at');
    const now = toDate(this.clock());
    if (date.getTime() <= now.getTime()) throw invalidField('effective_at', 'must be in the future');
    const actor = String(options.actor ?? 'system');
    const row = this.store.insert(TABLE, {
      id: newId('sch'), tenant_id: tenantId, patch: cloneValue(patch),
      // Preserve the caller's ISO-8601 representation for display and audit records.
      effective_at: text, status: 'pending', actor,
      reason: String(options.reason ?? 'settings.scheduled'),
      applied_version: null, applied_at: null, cancelled_at: null,
    });
    recordAudit(this.store, { tenantId, actor, action: 'settings.schedule.create', target: row.id, at: now });
    return present(row);
  }

  get(id) {
    const row = this.store.get(TABLE, id);
    if (!row) throw notFound(`schedule ${id}`);
    return present(row);
  }

  list(query = {}) {
    let rows = this.store.all(TABLE);
    if (query.tenant_id) rows = rows.filter((r) => r.tenant_id === query.tenant_id);
    if (query.status) rows = rows.filter((r) => r.status === query.status);
    rows.sort((a, b) => (a.created_at === b.created_at ? 0 : a.created_at < b.created_at ? 1 : -1));
    const page = paginate(rows, { limit: query.limit, offset: query.offset });
    return { rows: page.rows.map(present), total: page.total, next: page.next };
  }

  cancel(id, actor = 'system') {
    const existing = this.store.get(TABLE, id);
    if (!existing) throw notFound(`schedule ${id}`);
    if (existing.status !== 'pending') throw conflict(`schedule ${id} is already ${existing.status}`);
    const at = nowIso(this.clock);
    const updated = this.store.update(TABLE, id, (row) => Object.assign(row, { status: 'cancelled', cancelled_at: at }));
    recordAudit(this.store, { tenantId: existing.tenant_id, actor: String(actor), action: 'settings.schedule.cancel', target: id, at: this.clock() });
    return present(updated);
  }

  /**
   * Due schedules are applied in chronological order of `effective_at` (with
   * ties broken by creation order), so later scheduled times overwrite earlier
   * ones. Schedules whose tenant no longer exists are marked skipped.
   */
  runDue(at) {
    const cutoff = at === undefined ? toDate(this.clock()) : parseTimestamp(at, 'at').date;
    const due = this.store.find(TABLE, (row) => row.status === 'pending' && isExpired(row.effective_at, cutoff));
    const ordered = [...due].sort((left, right) => {
      const diff = toDate(left.effective_at).getTime() - toDate(right.effective_at).getTime();
      if (diff !== 0) return diff;
      if (left.created_at !== right.created_at) return left.created_at < right.created_at ? -1 : 1;
      return 0;
    });
    const applied = [];
    const skipped = [];
    const cutoffIso = cutoff.toISOString();
    for (const row of ordered) {
      if (!this.store.get('tenants', row.tenant_id)) {
        skipped.push(present(this.store.update(TABLE, row.id, (e) => Object.assign(e, { status: 'skipped', applied_at: cutoffIso }))));
        continue;
      }
      const rev = this.revisions.apply(row.tenant_id, row.patch, { actor: row.actor, reason: row.reason || `schedule:${row.id}`, auditAction: 'settings.schedule.apply' });
      applied.push(present(this.store.update(TABLE, row.id, (e) => Object.assign(e, { status: 'applied', applied_version: rev.version, applied_at: cutoffIso }))));
    }
    return { checked: due.length, applied: applied.length, skipped: skipped.length, rows: applied };
  }
}
