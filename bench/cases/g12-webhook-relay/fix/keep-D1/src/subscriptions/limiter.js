export const WINDOW_MS = 60_000;
export const DEFAULT_RATE_LIMIT = 60;

function toMillis(now) {
  const value = now instanceof Date ? now.getTime() : new Date(now).getTime();
  if (Number.isNaN(value)) throw new TypeError(`not a date: ${now}`);
  return value;
}

function validateLimit(value) {
  if (!Number.isInteger(value) || value < 1) throw new TypeError('maxPerMinute must be a whole number of at least 1');
  return value;
}

/**
 * Enforces a per-endpoint token bucket with capacity maxPerMinute that refills
 * continuously at maxPerMinute / 60 tokens per second.
 */
export class RateLimiter {
  constructor(options = {}) {
    this.defaultLimit = validateLimit(options.defaultLimit ?? DEFAULT_RATE_LIMIT);
    this.clock = options.clock ?? (() => new Date());
    this.limits = new Map();
    this.buckets = new Map();
  }

  #ensure(key, at) {
    const name = String(key);
    let bucket = this.buckets.get(name);
    if (!bucket) {
      const maxPerMinute = this.limits.get(name) ?? this.defaultLimit;
      bucket = { tokens: maxPerMinute, maxPerMinute, updatedAt: at, remainder: 0 };
      this.buckets.set(name, bucket);
    }
    return bucket;
  }

  #refill(bucket, at) {
    if (at <= bucket.updatedAt) return;
    const elapsed = at - bucket.updatedAt;
    const numerator = bucket.remainder + elapsed * bucket.maxPerMinute;
    const added = Math.floor(numerator / WINDOW_MS);
    bucket.tokens = Math.min(bucket.maxPerMinute, bucket.tokens + added);
    bucket.remainder = bucket.tokens >= bucket.maxPerMinute ? 0 : numerator % WINDOW_MS;
    bucket.updatedAt = at;
  }

  configure(key, maxPerMinute, now = this.clock()) {
    const name = String(key);
    const limit = validateLimit(maxPerMinute);
    const existing = this.buckets.get(name);
    if (existing) {
      this.#refill(existing, toMillis(now));
      existing.maxPerMinute = limit;
      if (existing.tokens >= limit) {
        existing.tokens = limit;
        existing.remainder = 0;
      }
    }
    this.limits.set(name, limit);
    return limit;
  }

  available(key, now = this.clock()) {
    const at = toMillis(now);
    const bucket = this.#ensure(key, at);
    this.#refill(bucket, at);
    return bucket.tokens;
  }

  nextAllowedAt(key, now = this.clock()) {
    const at = toMillis(now);
    const bucket = this.#ensure(key, at);
    this.#refill(bucket, at);
    if (bucket.tokens >= 1) return new Date(at).toISOString();
    return new Date(at + Math.ceil((WINDOW_MS - bucket.remainder) / bucket.maxPerMinute)).toISOString();
  }

  tryAcquire(key, now = this.clock()) {
    const at = toMillis(now);
    const bucket = this.#ensure(key, at);
    this.#refill(bucket, at);
    if (bucket.tokens < 1) {
      const waitMs = Math.ceil((WINDOW_MS - bucket.remainder) / bucket.maxPerMinute);
      return { allowed: false, remaining: 0, retry_after_ms: waitMs, next_allowed_at: new Date(at + waitMs).toISOString() };
    }
    bucket.tokens -= 1;
    return { allowed: true, remaining: bucket.tokens, retry_after_ms: 0, next_allowed_at: null };
  }

  status(key, now = this.clock()) {
    const at = toMillis(now);
    const bucket = this.#ensure(key, at);
    this.#refill(bucket, at);
    const next = bucket.tokens >= 1 ? at : at + Math.ceil((WINDOW_MS - bucket.remainder) / bucket.maxPerMinute);
    return { limit_per_minute: bucket.maxPerMinute, available: bucket.tokens, next_allowed_at: new Date(next).toISOString() };
  }

  reset(key) { this.buckets.delete(String(key)); }
  remove(key) { const name = String(key); this.buckets.delete(name); this.limits.delete(name); }

  snapshot(now = this.clock()) {
    const at = toMillis(now);
    const out = {};
    for (const key of [...new Set([...this.limits.keys(), ...this.buckets.keys()])].sort()) out[key] = this.status(key, at);
    return out;
  }
}
