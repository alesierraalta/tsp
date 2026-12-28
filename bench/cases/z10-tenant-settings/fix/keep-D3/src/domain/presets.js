import { badRequest, conflict, invalidField, notFound } from '../http/errors.js';
import { paginate } from '../store/query.js';
import { newId, slugify } from '../util/ids.js';
import { changedPaths, cloneValue, diffSettings, isEmptyDiff } from './diff.js';
import { defaultsFor, mergeSettings } from './settings.js';

const TABLE = 'settings_presets';
const present = (row) => ({
  id: row.id, slug: row.slug, name: row.name, description: row.description,
  patch: cloneValue(row.patch), created_by: row.created_by,
  created_at: row.created_at, updated_at: row.updated_at,
});

function validatePatch(patch) {
  if (patch === null || typeof patch !== 'object' || Array.isArray(patch)) {
    throw invalidField('patch', 'must be an object');
  }
  mergeSettings('tenant', defaultsFor('tenant'), patch);
  return cloneValue(patch);
}

/** Manages reusable partial tenant settings presets and multi-tenant rollouts. */
export class PresetService {
  constructor(options = {}) {
    this.store = options.store;
    if (!this.store) throw new TypeError('a preset store is required');
    this.settings = options.settings;
    if (!this.settings) throw new TypeError('a settings service is required');
    this.revisions = options.revisions;
    if (!this.revisions) throw new TypeError('a revision service is required');
    this.clock = options.clock ?? (() => new Date());
  }

  slugOf(name) {
    const clean = String(name ?? '').trim();
    if (clean.length < 2 || clean.length > 64) throw invalidField('name', 'must be between 2 and 64 characters');
    const slug = slugify(clean);
    if (slug.length < 2) throw invalidField('name', 'is too short to build a slug');
    return { name: clean, slug };
  }

  uniqueSlug(slug, ignoreId) {
    const clash = this.store.first(TABLE, (row) => row.slug === slug && row.id !== ignoreId);
    if (clash) throw conflict(`preset slug ${slug} is already used by ${clash.id}`);
    return slug;
  }

  create(input, actor = 'system') {
    if (input === null || typeof input !== 'object') throw badRequest('a preset body is required');
    const { name, slug } = this.slugOf(input.name);
    this.uniqueSlug(slug);
    return present(this.store.insert(TABLE, {
      id: newId('pre'), slug, name,
      description: String(input.description ?? '').trim().slice(0, 240),
      patch: validatePatch(input.patch), created_by: String(actor),
    }));
  }

  get(id) {
    const row = this.store.get(TABLE, id);
    if (!row) throw notFound(`preset ${id}`);
    return present(row);
  }

  list(query = {}) {
    let rows = this.store.all(TABLE);
    if (query.q) {
      const q = String(query.q).toLowerCase();
      rows = rows.filter((r) => r.name.toLowerCase().includes(q) || r.slug.includes(q) || r.description.toLowerCase().includes(q));
    }
    rows.sort((a, b) => (a.slug < b.slug ? -1 : a.slug > b.slug ? 1 : 0));
    const page = paginate(rows, { limit: query.limit, offset: query.offset });
    return { rows: page.rows.map(present), total: page.total, next: page.next };
  }

  update(id, changes) {
    const existing = this.get(id);
    if (changes === null || typeof changes !== 'object') throw badRequest('a preset update body is required');
    const next = {};
    if (changes.name !== undefined) {
      const { name, slug } = this.slugOf(changes.name);
      this.uniqueSlug(slug, existing.id);
      Object.assign(next, { name, slug });
    }
    if (changes.description !== undefined) next.description = String(changes.description ?? '').trim().slice(0, 240);
    if (changes.patch !== undefined) next.patch = validatePatch(changes.patch);
    return present(this.store.update(TABLE, existing.id, (row) => Object.assign(row, next)));
  }

  remove(id) {
    const existing = this.get(id);
    this.store.remove(TABLE, existing.id);
    return { id: existing.id, removed: true };
  }

  preview(presetId, tenantId) {
    const preset = this.get(presetId);
    const before = this.settings.getTenant(tenantId);
    const after = mergeSettings('tenant', before, preset.patch);
    const diff = diffSettings(before, after);
    const paths = changedPaths(before, after);
    return {
      preset_id: preset.id, preset_name: preset.name, tenant_id: tenantId,
      before: cloneValue(before), after: cloneValue(after), diff,
      summary: paths.length === 0 ? 'no changes' : paths.join(', '),
      changed: !isEmptyDiff(diff),
    };
  }

  apply(presetId, tenantId, options = {}) {
    const preset = this.get(presetId);
    const before = this.settings.getTenant(tenantId);
    const diff = diffSettings(before, mergeSettings('tenant', before, preset.patch));
    const revision = this.revisions.apply(tenantId, preset.patch, {
      actor: String(options.actor ?? 'system'),
      reason: String(options.reason ?? `preset:${preset.slug}`),
      auditAction: 'preset.apply',
    });
    return { tenant_id: tenantId, version: revision.version, diff, changed: !isEmptyDiff(diff) };
  }

  /**
   * Applying a preset to multiple tenants is all-or-nothing: if any tenant does
   * not exist or validation fails, no tenant's settings or revision history are
   * changed. Duplicate tenant ids are applied once in first-seen order.
   */
  async applyMany(presetId, tenantIds, options = {}) {
    const preset = this.get(presetId);
    if (!Array.isArray(tenantIds) || tenantIds.length === 0) {
      throw invalidField('tenant_ids', 'must be a non-empty array of tenant ids');
    }
    if (tenantIds.some((id) => typeof id !== 'string' || id.length === 0)) {
      throw invalidField('tenant_ids', 'must contain tenant ids');
    }
    const uniqueIds = [...new Set(tenantIds)];
    const actor = String(options.actor ?? 'system');
    const reason = String(options.reason ?? `preset:${preset.slug}`);
    return this.store.transaction(async () => {
      for (const tenantId of uniqueIds) {
        mergeSettings('tenant', this.settings.getTenant(tenantId), preset.patch);
      }
      const results = [];
      for (const tenantId of uniqueIds) {
        results.push(this.apply(preset.id, tenantId, { actor, reason }));
      }
      return { preset_id: preset.id, preset_name: preset.name, applied: results.length, results };
    });
  }
}
