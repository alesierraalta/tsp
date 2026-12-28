import { assertPayloadSize } from '../webhook/payload.js';
import { isRelayError } from '../util/errors.js';
import { canonical } from '../util/text.js';

/**
 * Publishes an event to every active subscription matching it. Each distinct
 * subscription receives its own queued delivery, including multiple
 * subscriptions on the same host with different URL paths.
 */
export class FanoutService {
  constructor(options = {}) {
    if (!options.registry) throw new TypeError('a subscription registry is required');
    if (!options.relay) throw new TypeError('a relay instance is required');
    this.registry = options.registry;
    this.relay = options.relay;
  }

  preview(event, entityId) {
    const wanted = canonical(event);
    if (wanted.length === 0) throw new TypeError('an event name is required');
    return this.registry.matching(wanted).map((sub) => ({
      subscription: sub.name,
      event: wanted,
      topic: sub.topic,
      url: sub.url,
      entity_id: entityId === undefined ? undefined : String(entityId),
    }));
  }

  publish(event, entityId, payload = {}, options = {}) {
    const wanted = canonical(event);
    if (wanted.length === 0) throw new TypeError('an event name is required');
    assertPayloadSize(payload);
    const matches = this.registry.matching(wanted);
    const results = [];
    let queued = 0;
    let duplicates = 0;
    let blocked = 0;

    for (const sub of matches) {
      const parsed = new URL(sub.url);
      const target = `${parsed.hostname}:${sub.name}`;
      const headers = { ...sub.headers, ...(options.headers ?? {}) };
      try {
        const row = this.relay.enqueue({
          event: wanted,
          topic: sub.topic,
          target,
          url: sub.url,
          entity_id: entityId,
          payload,
          headers,
          subscription: sub.name,
        });
        queued += 1;
        results.push({ subscription: sub.name, status: 'queued', delivery_id: row.id });
      } catch (error) {
        if (isRelayError(error) && error.code === 'conflict') {
          duplicates += 1;
          results.push({ subscription: sub.name, status: 'duplicate', error: error.message });
        } else if (isRelayError(error) && error.code === 'egress_blocked') {
          blocked += 1;
          results.push({ subscription: sub.name, status: 'blocked', error: error.message });
        } else {
          throw error;
        }
      }
    }

    return {
      event: wanted,
      entity_id: entityId === undefined ? undefined : String(entityId),
      matched: matches.length,
      queued,
      duplicates,
      blocked,
      results,
    };
  }

  replay(subscriptionName, options = {}) {
    const sub = this.registry.get(subscriptionName);
    const limit = options.limit ?? 50;
    const failed = this.relay.store
      .list({ status: 'failed', limit: options.scanLimit ?? 500 })
      .filter((row) => row.subscription === sub.name)
      .slice(0, limit);
    if (options.resetBreaker && this.relay.breaker) {
      this.relay.breaker.reset(sub.name);
    }
    return failed.map((row) => this.relay.retryNow(row.id));
  }
}
