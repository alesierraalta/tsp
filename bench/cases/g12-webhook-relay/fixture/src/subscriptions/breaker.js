export const DEFAULT_BREAKER = { failureThreshold: 3, cooldownMs: 30_000 };

function toMillis(now) {
  const value = now instanceof Date ? now.getTime() : new Date(now).getTime();
  if (Number.isNaN(value)) throw new TypeError(`not a date: ${now}`);
  return value;
}

/**
 * Tracks per-endpoint delivery failures and opens after failureThreshold
 * consecutive failures. Any successful delivery resets the failure count.
 */
export class CircuitBreaker {
  constructor(options = {}) {
    const threshold = options.failureThreshold ?? DEFAULT_BREAKER.failureThreshold;
    const cooldown = options.cooldownMs ?? DEFAULT_BREAKER.cooldownMs;
    if (!Number.isInteger(threshold) || threshold < 1) {
      throw new TypeError('failureThreshold must be a whole number of at least 1');
    }
    if (!Number.isInteger(cooldown) || cooldown < 0) {
      throw new TypeError('cooldownMs must be a non-negative whole number');
    }
    this.failureThreshold = threshold;
    this.cooldownMs = cooldown;
    this.clock = options.clock ?? (() => new Date());
    this.entries = new Map();
  }

  #entry(key) {
    const name = String(key);
    let entry = this.entries.get(name);
    if (!entry) {
      entry = { state: 'closed', failures: 0, openedAt: null, probeInFlight: false, trips: 0, lastFailureAt: null, lastSuccessAt: null };
      this.entries.set(name, entry);
    }
    return entry;
  }

  #effectiveState(entry, at) {
    return entry.state === 'open' && at - entry.openedAt >= this.cooldownMs ? 'half-open' : entry.state;
  }

  stateOf(key, now = this.clock()) {
    const entry = this.entries.get(String(key));
    return entry ? this.#effectiveState(entry, toMillis(now)) : 'closed';
  }

  canAttempt(key, now = this.clock()) {
    const at = toMillis(now);
    const entry = this.#entry(key);
    if (entry.state === 'closed') return true;
    if (entry.state === 'open') {
      if (at - entry.openedAt < this.cooldownMs) return false;
      entry.state = 'half-open';
      entry.probeInFlight = true;
      return true;
    }
    if (entry.probeInFlight) return false;
    entry.probeInFlight = true;
    return true;
  }

  releaseProbe(key) {
    const entry = this.entries.get(String(key));
    if (entry && entry.state === 'half-open') entry.probeInFlight = false;
  }

  recordSuccess(key, now = this.clock()) {
    const at = toMillis(now);
    const entry = this.#entry(key);
    if (entry.state === 'half-open' || entry.state === 'open') {
      entry.state = 'closed';
      entry.openedAt = null;
      entry.failures = 0;
      entry.probeInFlight = false;
    }
    entry.lastSuccessAt = new Date(at).toISOString();
    return this.#format(entry, at);
  }

  recordFailure(key, now = this.clock()) {
    const at = toMillis(now);
    const entry = this.#entry(key);
    entry.failures += 1;
    entry.lastFailureAt = new Date(at).toISOString();
    if (entry.state === 'half-open') {
      entry.state = 'open';
      entry.openedAt = at;
      entry.probeInFlight = false;
      entry.trips += 1;
    } else if (entry.state === 'open') {
      entry.openedAt = at;
      entry.probeInFlight = false;
    } else if (entry.failures >= this.failureThreshold) {
      entry.state = 'open';
      entry.openedAt = at;
      entry.probeInFlight = false;
      entry.trips += 1;
    }
    return this.#format(entry, at);
  }

  reset(key) { this.entries.delete(String(key)); }

  openKeys(now = this.clock()) {
    const at = toMillis(now);
    return [...this.entries.entries()].filter(([, e]) => this.#effectiveState(e, at) === 'open').map(([k]) => k).sort();
  }

  #format(entry, at) {
    const state = this.#effectiveState(entry, at);
    return {
      state,
      failures: entry.failures,
      trips: entry.trips,
      cooldown_remaining_ms: state === 'open' ? Math.max(0, this.cooldownMs - (at - entry.openedAt)) : 0,
      probe_in_flight: entry.probeInFlight,
      last_failure_at: entry.lastFailureAt,
      last_success_at: entry.lastSuccessAt,
    };
  }

  status(key, now = this.clock()) {
    const at = toMillis(now);
    const entry = this.entries.get(String(key));
    return entry
      ? this.#format(entry, at)
      : { state: 'closed', failures: 0, trips: 0, cooldown_remaining_ms: 0, probe_in_flight: false, last_failure_at: null, last_success_at: null };
  }

  snapshot(now = this.clock()) {
    const at = toMillis(now);
    const out = {};
    for (const key of [...this.entries.keys()].sort()) out[key] = this.#format(this.entries.get(key), at);
    return out;
  }
}
