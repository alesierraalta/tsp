import test from 'node:test';
import assert from 'node:assert/strict';
import { createRelay } from '../src/relay.js';
import { SubscriptionRegistry } from '../src/subscriptions/registry.js';
import { CircuitBreaker } from '../src/subscriptions/breaker.js';
import { RateLimiter } from '../src/subscriptions/limiter.js';
import { EgressRules } from '../src/egress/rules.js';

function makeClock(start = '2026-01-01T00:00:00.000Z') {
  let ms = new Date(start).getTime();
  return {
    now: () => new Date(ms),
    advance: (deltaMs) => {
      ms += deltaMs;
      return new Date(ms);
    },
  };
}

test('subscriptions validate fields, pause, resume, update and remove', () => {
  const clock = makeClock();
  const rules = new EgressRules({ allowlist: ['example.com'] });
  const registry = new SubscriptionRegistry({ rules, clock: clock.now });

  const sub = registry.add({
    name: 'Orders',
    url: 'https://hooks.example.com/orders',
    events: ['order.created', 'ORDER.CREATED'],
    topic: 'orders',
    maxPerMinute: 30,
    headers: { 'x-env': 'prod' },
  });
  assert.equal(sub.name, 'orders');
  assert.deepEqual(sub.events, ['order.created']);
  assert.equal(registry.count(), 1);
  assert.throws(() => registry.add({ name: 'orders', url: 'https://hooks.example.com/x', events: ['a'] }), /already exists/);
  assert.throws(() => registry.add({ name: 'bad2', url: 'https://other.test/hook', events: ['a'] }), /allowlist/);
  assert.throws(() => registry.update('orders', { url: 'https://other.test/hook' }), /allowlist/);
  const openRegistry = new SubscriptionRegistry({ rules: new EgressRules(), clock: clock.now });
  assert.throws(() => openRegistry.add({ name: 'bad', url: 'https://127.0.0.1/hook', events: ['a'] }), /internal address/);
  assert.throws(() => registry.add({ name: 'empty', url: 'https://hooks.example.com/e', events: [] }), /at least one event/);

  const updated = registry.update('orders', { maxPerMinute: 120, url: 'https://api.example.com/v2' });
  assert.equal(updated.maxPerMinute, 120);
  assert.equal(updated.url, 'https://api.example.com/v2');

  registry.pause('orders');
  assert.deepEqual(registry.matching('order.created'), []);
  registry.resume('orders');
  assert.equal(registry.matching('order.created').length, 1);

  assert.equal(registry.remove('orders').name, 'orders');
  assert.equal(registry.count(), 0);
  assert.throws(() => registry.get('orders'), /not found/);
});

test('fan-out publishes to matching subscriptions across hosts and skips duplicates', async () => {
  const clock = makeClock();
  const sent = [];
  const relay = createRelay({
    clock: clock.now,
    transport: async (url, init) => {
      sent.push({ url, body: init.body });
      return { status: 200 };
    },
  });

  relay.subscribe({
    name: 'billing',
    url: 'https://billing.example.com/webhooks',
    events: ['order.created'],
    topic: 'orders',
  });
  relay.subscribe({
    name: 'audit',
    url: 'https://audit.example.com/webhooks',
    events: ['*'],
    topic: 'orders',
  });
  relay.subscribe({
    name: 'paused',
    url: 'https://paused.example.com/webhooks',
    events: ['order.created'],
    topic: 'orders',
    enabled: false,
  });

  const plan = relay.previewPublish('order.created', 'ord_1');
  assert.deepEqual(plan.map((entry) => entry.subscription), ['audit', 'billing']);

  const first = relay.publish('order.created', 'ord_1', { id: 'ord_1', total: 4200 });
  assert.equal(first.matched, 2);
  assert.equal(first.queued, 2);
  assert.equal(first.duplicates, 0);

  const second = relay.publish('order.created', 'ord_1', { id: 'ord_1', total: 4200 });
  assert.equal(second.queued, 0);
  assert.equal(second.duplicates, 2);

  const results = await relay.drain(2);
  assert.equal(results.length, 2);
  assert.equal(sent.length, 2);
  assert.equal(relay.stats().subscriptions, 3);
});

test('circuit breaker opens after threshold, probes after cooldown and closes on success', () => {
  const clock = makeClock();
  const breaker = new CircuitBreaker({ failureThreshold: 3, cooldownMs: 30_000, clock: clock.now });

  assert.equal(breaker.stateOf('billing'), 'closed');
  assert.equal(breaker.canAttempt('billing'), true);

  breaker.recordFailure('billing');
  breaker.recordFailure('billing');
  assert.equal(breaker.stateOf('billing'), 'closed');
  breaker.recordFailure('billing');
  assert.equal(breaker.stateOf('billing'), 'open');
  assert.equal(breaker.canAttempt('billing'), false);
  assert.deepEqual(breaker.openKeys(), ['billing']);

  clock.advance(29_999);
  assert.equal(breaker.canAttempt('billing'), false);

  clock.advance(1);
  assert.equal(breaker.stateOf('billing'), 'half-open');
  assert.equal(breaker.canAttempt('billing'), true);
  assert.equal(breaker.canAttempt('billing'), false);

  breaker.recordSuccess('billing');
  assert.equal(breaker.stateOf('billing'), 'closed');
  assert.equal(breaker.status('billing').failures, 0);
});

test('rate limiter enforces maxPerMinute and refills over time', () => {
  const clock = makeClock();
  const limiter = new RateLimiter({ defaultLimit: 6, clock: clock.now });

  for (let i = 0; i < 6; i += 1) {
    assert.equal(limiter.tryAcquire('billing').allowed, true);
  }
  const denied = limiter.tryAcquire('billing');
  assert.equal(denied.allowed, false);
  assert.equal(denied.remaining, 0);

  clock.advance(10_000);
  assert.equal(limiter.tryAcquire('billing').allowed, true);
  assert.equal(limiter.tryAcquire('billing').allowed, false);

  clock.advance(60_000);
  assert.equal(limiter.available('billing'), 6);
});

test('dispatcher defers open endpoints without starving healthy ones and supports replay', async () => {
  const clock = makeClock();
  const relay = createRelay({
    clock: clock.now,
    config: { maxAttempts: 1, batchSize: 1 },
    breakerOptions: { failureThreshold: 1, cooldownMs: 60_000 },
    transport: async (url) => {
      if (url.includes('down.example.com')) return { status: 503 };
      return { status: 200 };
    },
  });

  relay.subscribe({
    name: 'down',
    url: 'https://down.example.com/hook',
    events: ['order.created'],
    topic: 'orders',
  });
  relay.subscribe({
    name: 'healthy',
    url: 'https://healthy.example.com/hook',
    events: ['order.created'],
    topic: 'orders',
  });

  relay.publish('order.created', 'ord_1', { id: 'ord_1' });
  const first = await relay.runOnce();
  assert.equal(first.length, 1);
  assert.equal(first[0].status, 'failed');
  assert.equal(relay.subscriptionStatus('down').breaker.state, 'open');

  const second = await relay.runOnce();
  assert.equal(second.length, 1);
  assert.equal(second[0].status, 'delivered');

  relay.publish('order.created', 'ord_2', { id: 'ord_2' });
  const third = await relay.runOnce();
  assert.equal(third.length, 1);
  assert.equal(third[0].status, 'delivered');

  const replayed = relay.replaySubscription('down', { resetBreaker: true });
  assert.equal(replayed.length, 1);
  assert.equal(relay.subscriptionStatus('down').breaker.state, 'closed');

  relay.unsubscribe('down');
  assert.equal(relay.subscriptions.count(), 1);
});
