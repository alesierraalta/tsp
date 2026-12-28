import { newId } from '../util/ids.js';
import { singleLine, slugify } from '../util/text.js';
import { assertSafeKeys, clone } from '../util/json.js';
import { isPast, toIso } from '../util/time.js';
import { badRequest, conflict, notFound } from '../util/errors.js';
import { mergeWindows, windowContains } from '../schedule/windows.js';
import { runSync } from '../store/transactions.js';

export const RELEASE_STATUSES = ['draft', 'scheduled', 'published', 'failed', 'cancelled', 'rolled_back'];

export const RELEASE_TRANSITIONS = {
  draft: ['scheduled', 'published', 'failed', 'cancelled'],
  scheduled: ['draft', 'scheduled', 'published', 'failed', 'cancelled'],
  failed: ['draft', 'scheduled', 'published', 'cancelled'],
  published: ['rolled_back'],
  cancelled: [],
  rolled_back: [],
};

const EDITABLE_STATUSES = new Set(['draft', 'scheduled', 'failed']);
const ACTIVE_STATUSES = new Set(['draft', 'scheduled']);

export function canReleaseTransition(from, to) {
  return (RELEASE_TRANSITIONS[from] ?? []).includes(to);
}

export function assertReleaseTransition(from, to) {
  if (!canReleaseTransition(from, to)) throw conflict('invalid_transition', `a ${from} release cannot become ${to}`);
  return true;
}

function normalizeStagedValues(input) {
  if (input === null || typeof input !== 'object' || Array.isArray(input) || input instanceof Date) {
    throw badRequest('invalid_staged_values', 'staged_values must be a plain object');
  }
  try {
    assertSafeKeys(input);
  } catch (error) {
    throw badRequest('unsafe_key', error.message);
  }
  return Object.fromEntries(Object.entries(input).filter(([, value]) => value !== undefined).map(([key, value]) => [key, clone(value)]));
}

function mergeStagedValues(base, patch) {
  const out = clone(base ?? {});
  for (const [key, value] of Object.entries(patch ?? {})) {
    if (value === undefined) delete out[key];
    else out[key] = clone(value);
  }
  return out;
}

export function releaseView(release) {
  return {
    id: release.id,
    name: release.name,
    slug: release.slug,
    description: release.description,
    status: release.status,
    version: release.version,
    publish_at: release.publish_at,
    published_at: release.published_at,
    cancelled_at: release.cancelled_at,
    rolled_back_at: release.rolled_back_at,
    last_error: release.last_error,
    entry_count: release.entries.length,
    entries: clone(release.entries),
    rollback_available: Array.isArray(release.prior_states) && release.prior_states.length > 0,
    created_by: release.created_by,
    created_at: release.created_at,
    updated_at: release.updated_at,
  };
}

/**
 * Manages content release bundles, staged entry overrides, version baselines, and scheduling.
 */
export class ReleaseService {
  constructor(options = {}) {
    this.store = options.store;
    this.entries = options.entries;
    this.clock = options.clock ?? (() => new Date());
    this._blackoutWindows = [];
    if (Array.isArray(options.blackoutWindows) && options.blackoutWindows.length > 0) this.setBlackoutWindows(options.blackoutWindows);
  }

  setBlackoutWindows(windows = []) {
    try {
      this._blackoutWindows = mergeWindows(windows);
    } catch (error) {
      throw badRequest('invalid_window', error.message);
    }
    return this.blackoutWindows();
  }

  blackoutWindows() {
    return clone(this._blackoutWindows);
  }

  assertOutsideBlackout(when) {
    const blocked = this._blackoutWindows.find((window) => windowContains(window, when));
    if (blocked) throw conflict('blackout_window', `cannot schedule inside blackout window ${blocked.from} to ${blocked.to}`);
    return true;
  }

  assertSlugFree(slug, exceptId) {
    if (this.store.findOne('releases', (release) => release.slug === slug && release.id !== exceptId)) {
      throw conflict('duplicate_release_slug', `release slug ${slug} already exists`);
    }
  }

  assertEntryAvailable(entryId, exceptReleaseId) {
    const owner = this.store.findOne(
      'releases',
      (release) => ACTIVE_STATUSES.has(release.status) && release.id !== exceptReleaseId && release.entries.some((member) => member.entry_id === entryId),
    );
    if (owner) throw conflict('entry_in_release', `entry ${entryId} already belongs to active release ${owner.slug}`);
  }

  assertEditable(release) {
    if (!EDITABLE_STATUSES.has(release.status)) throw conflict('release_locked', `a ${release.status} release cannot be modified`);
  }

  create(input = {}, options = {}) {
    const name = singleLine(input.name ?? '');
    if (name === '' || name.length > 120) throw badRequest('invalid_release', 'name must be between 1 and 120 characters');
    const slug = input.slug !== undefined && String(input.slug).trim() !== '' ? slugify(input.slug) : slugify(name);
    const description = singleLine(String(input.description ?? '')).slice(0, 1000);
    const actor = singleLine(options.actor ?? input.created_by ?? 'system');

    return runSync(this.store, () => {
      this.assertSlugFree(slug);
      const id = newId('rel');
      const at = new Date(this.clock()).toISOString();
      this.store.insert('releases', id, {
        id, name, slug, description, status: 'draft', version: 1,
        publish_at: null, published_at: null, cancelled_at: null, rolled_back_at: null,
        cancel_reason: '', last_error: null, entries: [], prior_states: [],
        created_by: actor, created_at: at, updated_at: at,
      });
      for (const item of Array.isArray(input.entries) ? input.entries : []) {
        this.addEntry(id, typeof item === 'string' ? item : item?.entry_id, typeof item === 'string' ? {} : item ?? {});
      }
      if (input.publish_at !== undefined && input.publish_at !== null && String(input.publish_at).trim() !== '') {
        return this.schedule(id, input.publish_at);
      }
      return this.get(id);
    });
  }

  get(id) {
    return this.store.require('releases', String(id));
  }

  findBySlug(slug) {
    const found = this.store.findOne('releases', (release) => release.slug === slugify(String(slug ?? '')));
    if (!found) throw notFound(`release ${slug}`);
    return found;
  }

  list(options = {}) {
    return this.store
      .find('releases', (release) => options.status === undefined || release.status === options.status)
      .sort((a, b) => (a.updated_at !== b.updated_at ? (a.updated_at < b.updated_at ? 1 : -1) : a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
  }

  update(id, patch = {}) {
    const current = this.get(id);
    this.assertEditable(current);
    const nextName = patch.name !== undefined ? singleLine(patch.name ?? '') : current.name;
    if (nextName === '' || nextName.length > 120) throw badRequest('invalid_release', 'name must be between 1 and 120 characters');
    let nextSlug = current.slug;
    if (patch.slug !== undefined) {
      if (String(patch.slug).trim() === '') throw badRequest('invalid_release', 'slug may not be blank');
      nextSlug = slugify(patch.slug);
      if (nextSlug !== current.slug) this.assertSlugFree(nextSlug, current.id);
    }
    const nextDescription = patch.description !== undefined ? singleLine(String(patch.description ?? '')).slice(0, 1000) : current.description;
    let nextStatus = current.status;
    let nextPublishAt = current.publish_at;
    let nextLastError = current.last_error;
    if (patch.publish_at === null) {
      nextPublishAt = null;
      if (nextStatus === 'scheduled') nextStatus = 'draft';
    } else if (patch.publish_at !== undefined) {
      const iso = toIso(patch.publish_at);
      if (!iso) throw badRequest('invalid_publish_at', 'publish_at must be a valid date');
      this.assertOutsideBlackout(iso);
      if (current.entries.length === 0) throw badRequest('empty_release', 'a release needs at least one entry before scheduling');
      for (const member of current.entries) this.assertEntryAvailable(member.entry_id, current.id);
      nextPublishAt = iso;
      nextStatus = 'scheduled';
      nextLastError = null;
    }
    const next = { ...current, name: nextName, slug: nextSlug, description: nextDescription, status: nextStatus, publish_at: nextPublishAt, last_error: nextLastError, version: current.version + 1, updated_at: new Date(this.clock()).toISOString() };
    this.store.replace('releases', current.id, next);
    return next;
  }

  addEntry(releaseId, entryId, options = {}) {
    const release = this.get(releaseId);
    this.assertEditable(release);
    if (entryId === undefined || entryId === null || String(entryId).trim() === '') throw badRequest('invalid_entry', 'entry_id is required');
    const entry = this.entries.get(String(entryId));
    const stagedPatch = options.staged_values !== undefined ? normalizeStagedValues(options.staged_values) : undefined;
    this.assertEntryAvailable(entry.id, release.id);

    const at = new Date(this.clock()).toISOString();
    const index = release.entries.findIndex((member) => member.entry_id === entry.id);
    const nextEntries = clone(release.entries);
    if (index >= 0) {
      const existing = nextEntries[index];
      nextEntries[index] = {
        entry_id: entry.id,
        type: entry.type,
        locale: entry.locale,
        base_version: existing.base_version,
        staged_values: stagedPatch !== undefined ? mergeStagedValues(existing.staged_values, stagedPatch) : clone(existing.staged_values),
        note: options.note !== undefined ? singleLine(String(options.note)) : existing.note,
        added_at: existing.added_at,
        updated_at: at,
      };
    } else {
      nextEntries.push({
        entry_id: entry.id, type: entry.type, locale: entry.locale,
        base_version: entry.version, staged_values: stagedPatch ?? {},
        note: options.note !== undefined ? singleLine(String(options.note)) : '',
        added_at: at, updated_at: at,
      });
    }
    const next = { ...release, entries: nextEntries, version: release.version + 1, updated_at: at };
    this.store.replace('releases', release.id, next);
    return next;
  }

  removeEntry(releaseId, entryId) {
    const release = this.get(releaseId);
    this.assertEditable(release);
    const targetId = String(entryId);
    const nextEntries = release.entries.filter((member) => member.entry_id !== targetId);
    if (nextEntries.length === release.entries.length) throw notFound(`entry ${targetId} in release ${release.slug}`);
    const isNowEmpty = nextEntries.length === 0;
    const nextStatus = isNowEmpty && release.status === 'scheduled' ? 'draft' : release.status;
    const nextPublishAt = isNowEmpty && release.status === 'scheduled' ? null : release.publish_at;
    const next = { ...release, entries: nextEntries, status: nextStatus, publish_at: nextPublishAt, version: release.version + 1, updated_at: new Date(this.clock()).toISOString() };
    this.store.replace('releases', release.id, next);
    return next;
  }

  schedule(releaseId, when) {
    const release = this.get(releaseId);
    assertReleaseTransition(release.status, 'scheduled');
    const iso = toIso(when);
    if (!iso) throw badRequest('invalid_publish_at', 'publish_at must be a valid date');
    this.assertOutsideBlackout(iso);
    if (release.entries.length === 0) throw badRequest('empty_release', 'a release needs at least one entry before scheduling');
    for (const member of release.entries) this.assertEntryAvailable(member.entry_id, release.id);
    const next = { ...release, status: 'scheduled', publish_at: iso, last_error: null, version: release.version + 1, updated_at: new Date(this.clock()).toISOString() };
    this.store.replace('releases', release.id, next);
    return next;
  }

  cancel(releaseId, options = {}) {
    const release = this.get(releaseId);
    assertReleaseTransition(release.status, 'cancelled');
    const at = new Date(this.clock()).toISOString();
    const next = { ...release, status: 'cancelled', publish_at: null, cancelled_at: at, cancel_reason: singleLine(String(options.reason ?? '')), version: release.version + 1, updated_at: at };
    this.store.replace('releases', release.id, next);
    return next;
  }

  due(at = this.clock()) {
    const cutoff = toIso(at);
    if (!cutoff) throw badRequest('invalid_time', 'at must be a valid date');
    return this.store
      .find('releases', (release) => release.status === 'scheduled' && release.publish_at !== null && isPast(release.publish_at, () => cutoff))
      .sort((a, b) => (a.publish_at !== b.publish_at ? (a.publish_at < b.publish_at ? -1 : 1) : a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
  }

  setStatusRecord(releaseId, patch = {}) {
    const release = this.get(releaseId);
    const next = { ...release, ...patch, version: release.version + 1, updated_at: new Date(this.clock()).toISOString() };
    this.store.replace('releases', release.id, next);
    return next;
  }
}
