import { createHmac, timingSafeEqual } from 'node:crypto';
import { Deliveries } from './deliveries.js';
import { compileHooks, runHook } from './hooks.js';

const PREFIX = 'refs/heads/';

function signed(secret, body, header) {
  const expected = Buffer.from(`sha256=${createHmac('sha256', secret).update(body).digest('hex')}`);
  const given = Buffer.from(String(header ?? ''));
  return given.length === expected.length && timingSafeEqual(given, expected);
}

function pushedBranch(body) {
  let event;
  try {
    event = JSON.parse(body);
  } catch {
    return undefined;
  }
  if (typeof event?.ref !== 'string') return undefined;
  if (!event.ref.startsWith(PREFIX) || event.deleted) return null;
  return event.ref.slice(PREFIX.length);
}

export function createWebhook({ secret, hooks }) {
  if (!secret) throw new TypeError('a secret is required');
  const compiled = compileHooks(hooks);
  const deliveries = new Deliveries();

  async function runAll(branch) {
    const results = [];
    for (const hook of compiled.filter(({ pattern }) => pattern.test(branch))) {
      results.push(await runHook(hook, branch));
    }
    return results;
  }

  return async function handle({ headers, body }) {
    if (!signed(secret, body, headers['x-hub-signature-256'])) {
      return { status: 401, outcome: 'rejected', results: [] };
    }
    if (headers['x-github-event'] !== 'push') return { status: 200, outcome: 'ignored', results: [] };
    const id = headers['x-github-delivery'];
    const branch = pushedBranch(body);
    if (!id || branch === undefined) return { status: 400, outcome: 'rejected', results: [] };
    if (branch === null) return { status: 200, outcome: 'ignored', results: [] };

    const results = await deliveries.once(id, () => runAll(branch));
    if (results === null) return { status: 200, outcome: 'duplicate', results: [] };
    const status = results.every((result) => result.ok) ? 200 : 500;
    return { status, outcome: 'ran', results };
  };
}
