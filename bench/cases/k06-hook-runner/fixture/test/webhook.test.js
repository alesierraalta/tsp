import assert from 'node:assert/strict';
import { createHmac } from 'node:crypto';
import { test } from 'node:test';
import { createWebhook } from '../src/webhook.js';

const secret = 'test-secret';

function push(ref, { id = 'd-1', key = secret } = {}) {
  const body = JSON.stringify({ ref });
  const signature = `sha256=${createHmac('sha256', key).update(body).digest('hex')}`;
  const headers = {
    'x-github-event': 'push',
    'x-github-delivery': id,
    'x-hub-signature-256': signature,
  };
  return { headers, body };
}

const hooks = [{ branches: 'release/*', command: 'echo deploy {branch}' }];

test('runs the hooks that match the branch', async () => {
  const handle = createWebhook({ secret, hooks });
  const reply = await handle(push('refs/heads/release/1.2'));
  assert.equal(reply.status, 200);
  assert.deepEqual(reply.results.map((result) => result.stdout), ['deploy release/1.2\n']);
});

test('runs a delivery once', async () => {
  const handle = createWebhook({ secret, hooks });
  await handle(push('refs/heads/release/2'));
  assert.equal((await handle(push('refs/heads/release/2'))).outcome, 'duplicate');
});

test('ignores tags and refuses a wrong signature', async () => {
  const handle = createWebhook({ secret, hooks });
  assert.equal((await handle(push('refs/tags/v1'))).outcome, 'ignored');
  assert.equal((await handle(push('refs/heads/release/3', { key: 'other' }))).status, 401);
});

test('reports a failing command', async () => {
  const handle = createWebhook({ secret, hooks: [{ branches: 'main', command: 'exit 3' }] });
  assert.equal((await handle(push('refs/heads/main'))).status, 500);
});
