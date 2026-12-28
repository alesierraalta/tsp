import { badRequest } from '../util/errors.js';
import { clone } from '../util/json.js';
import { isBlank, singleLine } from '../util/text.js';
import { addMilliseconds, nowIso, toInstant, toIso } from '../util/time.js';

const DAY_MS = 24 * 60 * 60 * 1000;

export function suppressionKey(tenant, user) {
  return JSON.stringify([String(tenant ?? ''), String(user ?? '')]);
}

export function isExpiredEntry(entry, now) {
  if (!entry?.expires_at) return false;
  const expiry = toInstant(entry.expires_at)?.getTime();
  if (expiry === undefined) return false;
  return expiry <= new Date(now).getTime();
}

function resolveExpiry(options = {}, clock = () => new Date()) {
  if (options.expires_at !== undefined && options.expires_at !== null && options.expires_at !== '') {
    const iso = toIso(options.expires_at);
    if (!iso) throw badRequest('invalid_expiry', `expires_at ${options.expires_at} is not a valid timestamp`);
    return iso;
  }
  if (options.ttl_days !== undefined && options.ttl_days !== null) {
    const days = Number(options.ttl_days);
    if (!Number.isFinite(days) || days <= 0) {
      throw badRequest('invalid_ttl', 'ttl_days must be a positive number');
    }
    return addMilliseconds(clock(), Math.round(days * DAY_MS)).toISOString();
  }
  return null;
}

export class SuppressionBook {
  constructor(options = {}) {
    this.clock = options.clock ?? (() => new Date());
    this.entries = new Map();
    // Active keys are indexed in a set so ingest checks stay a single lookup.
    this.activeKeys = new Set();
  }

  add(tenant, user, options = {}) {
    if (isBlank(tenant)) throw badRequest('invalid_tenant', 'a tenant is required');
    if (isBlank(user)) throw badRequest('invalid_user', 'a user identifier is required');
    const key = suppressionKey(tenant, user);
    const now = nowIso(this.clock);
    const existing = this.entries.get(key);
    const expiresAt = resolveExpiry(options, this.clock);
    const entry = {
      tenant: String(tenant),
      user: String(user),
      reason: singleLine(options.reason ?? existing?.reason ?? 'erasure'),
      request_id: options.request_id ?? existing?.request_id ?? null,
      created_at: existing?.created_at ?? now,
      updated_at: now,
      expires_at: expiresAt,
    };
    this.entries.set(key, entry);
    if (isExpiredEntry(entry, now)) this.activeKeys.delete(key);
    else this.activeKeys.add(key);
    return clone(entry);
  }

  remove(tenant, user) {
    const key = suppressionKey(tenant, user);
    this.activeKeys.delete(key);
    return this.entries.delete(key);
  }

  get(tenant, user) {
    const entry = this.entries.get(suppressionKey(tenant, user));
    if (!entry) return undefined;
    return { ...clone(entry), active: !isExpiredEntry(entry, this.clock()) };
  }

  isSuppressed(tenant, user) {
    if (isBlank(user)) return false;
    const key = suppressionKey(tenant, user);
    const entry = this.entries.get(key);
    if (!entry) {
      this.activeKeys.delete(key);
      return false;
    }
    if (isExpiredEntry(entry, this.clock())) {
      this.activeKeys.delete(key);
      return false;
    }
    return true;
  }

  list(tenant, options = {}) {
    const now = this.clock();
    const includeExpired = options.include_expired === true;
    const out = [];
    for (const entry of this.entries.values()) {
      if (tenant !== undefined && entry.tenant !== String(tenant)) continue;
      const expired = isExpiredEntry(entry, now);
      if (expired && !includeExpired) continue;
      out.push({ ...clone(entry), active: !expired });
    }
    return out.sort((left, right) => (left.user < right.user ? -1 : left.user > right.user ? 1 : 0));
  }

  prune() {
    const now = this.clock();
    let removed = 0;
    for (const [key, entry] of [...this.entries.entries()]) {
      if (!isExpiredEntry(entry, now)) continue;
      this.entries.delete(key);
      this.activeKeys.delete(key);
      removed += 1;
    }
    return removed;
  }

  stats(tenant) {
    const now = this.clock();
    let active = 0;
    let expired = 0;
    for (const entry of this.entries.values()) {
      if (tenant !== undefined && entry.tenant !== String(tenant)) continue;
      if (isExpiredEntry(entry, now)) expired += 1;
      else active += 1;
    }
    return { total: active + expired, active, expired };
  }
}
