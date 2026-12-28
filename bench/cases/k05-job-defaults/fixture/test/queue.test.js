import assert from 'node:assert/strict';
import { test } from 'node:test';
import { JobQueue } from '../src/queue.js';

const instant = async () => {};

test('passes payload and merged headers to the handler', async () => {
  const queue = new JobQueue({ sleep: instant });
  queue.add('mail', { to: 'a' }, { headers: { 'x-source': 'web' } });
  const seen = [];
  await queue.run(async (job) => seen.push(job));
  assert.deepEqual(seen[0].payload, { to: 'a' });
  assert.deepEqual(seen[0].headers, { 'x-client': 'job-queue', 'x-source': 'web' });
});

test('retries with a growing wait, then gives up', async () => {
  const waits = [];
  const queue = new JobQueue({ sleep: async (ms) => waits.push(ms) });
  queue.add('flaky', null, { retries: 2 });
  const report = await queue.run(async () => {
    throw new Error('down');
  });
  assert.deepEqual(report, { done: [], failed: ['flaky'] });
  assert.deepEqual(waits, [100, 200]);
});

test('keeps one waiting job per key', async () => {
  const queue = new JobQueue({ sleep: instant });
  queue.add('sync', 1, { key: 'k' });
  queue.add('sync', 2, { key: 'k' });
  const payloads = [];
  await queue.run(async (job) => payloads.push(job.payload));
  assert.deepEqual(payloads, [2]);
});

test('refuses unknown options', () => {
  assert.throws(() => new JobQueue().add('x', null, { retry: 1 }), /unknown option retry/);
});
