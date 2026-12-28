import { assertTarget } from '../egress/url.js';
import { DEFAULT_TOPICS, TopicRegistry } from '../jobs/topics.js';
import { conflict, notFound } from '../util/errors.js';
import { canonical } from '../util/text.js';

const SUBSCRIPTION_NAME = /^[a-z][a-z0-9._-]{0,48}$/;
export const DEFAULT_MAX_PER_MINUTE = 60;
const MAX_LIMIT_PER_MINUTE = 60_000;

function validateName(name) {
  const text = canonical(name);
  if (!SUBSCRIPTION_NAME.test(text)) throw new TypeError(`not a subscription name: ${name}`);
  return text;
}

function validateEvents(events) {
  if (!Array.isArray(events) || events.length === 0) {
    throw new TypeError('a subscription needs at least one event');
  }
  const seen = new Set();
  const out = [];
  for (const entry of events) {
    if (typeof entry !== 'string') throw new TypeError('subscription events must be strings');
    const clean = canonical(entry);
    if (clean.length === 0) throw new TypeError('subscription events cannot be empty');
    if (seen.has(clean)) continue;
    seen.add(clean);
    out.push(clean);
  }
  return out;
}

function validateMaxPerMinute(value) {
  if (value === undefined || value === null) return DEFAULT_MAX_PER_MINUTE;
  if (!Number.isInteger(value) || value < 1 || value > MAX_LIMIT_PER_MINUTE) {
    throw new TypeError(`maxPerMinute must be a whole number between 1 and ${MAX_LIMIT_PER_MINUTE}`);
  }
  return value;
}

function validateHeaders(headers) {
  if (headers === undefined || headers === null) return {};
  if (typeof headers !== 'object' || Array.isArray(headers)) {
    throw new TypeError('subscription headers must be an object');
  }
  const out = {};
  for (const [key, value] of Object.entries(headers)) out[key] = String(value);
  return out;
}

function clone(entry) {
  return { ...entry, events: [...entry.events], headers: { ...entry.headers } };
}

/**
 * Stores named webhook subscriptions and validates every target URL against the
 * relay's egress rules when a subscription is created or updated.
 */
export class SubscriptionRegistry {
  constructor(options = {}) {
    if (!options.rules) throw new TypeError('egress rules are required');
    this.rules = options.rules;
    this.topics = options.topics ?? new TopicRegistry(DEFAULT_TOPICS);
    this.clock = options.clock ?? (() => new Date());
    this.subscriptions = new Map();
  }

  add(spec) {
    if (!spec || typeof spec !== 'object') throw new TypeError('a subscription object is required');
    const name = validateName(spec.name);
    if (this.subscriptions.has(name)) throw conflict(`subscription ${name} already exists`);
    const url = assertTarget(spec.url, this.rules);
    const topic = this.topics.get(spec.topic ?? 'default');
    const now = new Date(this.clock()).toISOString();
    const stored = {
      name,
      url: url.href,
      events: validateEvents(spec.events),
      topic: topic.name,
      maxPerMinute: validateMaxPerMinute(spec.maxPerMinute),
      headers: validateHeaders(spec.headers),
      enabled: spec.enabled !== false,
      created_at: now,
      updated_at: now,
    };
    this.subscriptions.set(name, stored);
    return clone(stored);
  }

  get(name) {
    const entry = this.subscriptions.get(canonical(name));
    if (!entry) throw notFound(`subscription ${name}`);
    return clone(entry);
  }

  find(name) {
    const entry = this.subscriptions.get(canonical(name));
    return entry ? clone(entry) : undefined;
  }

  update(name, patch) {
    if (!patch || typeof patch !== 'object') throw new TypeError('a subscription update object is required');
    const key = canonical(name);
    const entry = this.subscriptions.get(key);
    if (!entry) throw notFound(`subscription ${name}`);
    const next = clone(entry);
    if (Object.hasOwn(patch, 'url')) next.url = assertTarget(patch.url, this.rules).href;
    if (Object.hasOwn(patch, 'events')) next.events = validateEvents(patch.events);
    if (Object.hasOwn(patch, 'topic')) next.topic = this.topics.get(patch.topic).name;
    if (Object.hasOwn(patch, 'maxPerMinute')) next.maxPerMinute = validateMaxPerMinute(patch.maxPerMinute);
    if (Object.hasOwn(patch, 'headers')) next.headers = validateHeaders(patch.headers);
    if (Object.hasOwn(patch, 'enabled')) {
      if (typeof patch.enabled !== 'boolean') throw new TypeError('enabled must be a boolean');
      next.enabled = patch.enabled;
    }
    next.updated_at = new Date(this.clock()).toISOString();
    this.subscriptions.set(key, next);
    return clone(next);
  }

  pause(name) { return this.update(name, { enabled: false }); }
  resume(name) { return this.update(name, { enabled: true }); }

  remove(name) {
    const key = canonical(name);
    const entry = this.subscriptions.get(key);
    if (!entry) throw notFound(`subscription ${name}`);
    this.subscriptions.delete(key);
    return clone(entry);
  }

  matching(event) {
    const wanted = canonical(event);
    return this.list({ enabled: true }).filter((entry) => entry.events.includes('*') || entry.events.includes(wanted));
  }

  list(filters = {}) {
    let entries = [...this.subscriptions.values()];
    if (Object.hasOwn(filters, 'enabled') && filters.enabled !== undefined) {
      entries = entries.filter((entry) => entry.enabled === filters.enabled);
    }
    entries.sort((left, right) => (left.name < right.name ? -1 : left.name > right.name ? 1 : 0));
    return entries.map(clone);
  }

  names() { return this.list().map((entry) => entry.name); }
  count() { return this.subscriptions.size; }
  describe() { return this.list().map((e) => `${e.name}:${e.events.join('|')}:${e.enabled ? 'on' : 'off'}`); }
}
