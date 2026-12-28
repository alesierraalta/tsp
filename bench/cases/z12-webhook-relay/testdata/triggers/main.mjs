import { pathToFileURL } from 'node:url';
import path from 'node:path';

const targetDir = process.argv[2] ?? 'fixture';
const selected = process.argv[3];

const base = path.resolve(process.cwd(), targetDir);
const { createRelay } = await import(pathToFileURL(path.join(base, 'src/relay.js')).href);
const { CircuitBreaker } = await import(pathToFileURL(path.join(base, 'src/subscriptions/breaker.js')).href);
const { RateLimiter } = await import(pathToFileURL(path.join(base, 'src/subscriptions/limiter.js')).href);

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

function runD1() {
  const clock = makeClock();
  const relay = createRelay({
    clock: clock.now,
    transport: async () => ({ status: 200 }),
  });
  relay.subscribe({
    name: 'billing',
    url: 'https://hooks.example.com/billing',
    events: ['order.created'],
    topic: 'orders',
  });
  relay.subscribe({
    name: 'audit',
    url: 'https://hooks.example.com/audit',
    events: ['order.created'],
    topic: 'orders',
  });
  const res = relay.publish('order.created', 'ord_1', { id: 'ord_1' });
  console.log(`D1 same-host publish: matched=${res.matched} queued=${res.queued} duplicates=${res.duplicates}`);
}

function runD2() {
  const clock = makeClock();
  const breaker = new CircuitBreaker({ failureThreshold: 3, cooldownMs: 30_000, clock: clock.now });
  breaker.recordFailure('billing');
  breaker.recordFailure('billing');
  breaker.recordSuccess('billing');
  breaker.recordFailure('billing');
  const status = breaker.status('billing');
  console.log(`D2 fail-fail-succeed-fail: state=${status.state} failures=${status.failures}`);
}

function runD3() {
  const clock = makeClock();
  const limiter = new RateLimiter({ defaultLimit: 6, clock: clock.now });
  for (let i = 0; i < 6; i += 1) limiter.tryAcquire('billing');
  clock.advance(5_000);
  const at5 = limiter.tryAcquire('billing').allowed;
  clock.advance(5_000);
  const at10 = limiter.tryAcquire('billing').allowed;
  clock.advance(5_000);
  const at15 = limiter.tryAcquire('billing').allowed;
  clock.advance(5_000);
  const at20 = limiter.tryAcquire('billing').allowed;
  console.log(`D3 poll every 5s at 6/min: t5=${at5} t10=${at10} t15=${at15} t20=${at20}`);
}

const runners = { D1: runD1, D2: runD2, D3: runD3 };
if (!selected || !(selected in runners)) {
  console.error(`expected defect id D1, D2 or D3, got ${selected}`);
  process.exit(2);
}
runners[selected]();
