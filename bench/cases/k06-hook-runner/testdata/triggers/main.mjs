import { createHmac } from 'node:crypto';
import { existsSync } from 'node:fs';
import { mkdtemp, rm, writeFile } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { pathToFileURL } from 'node:url';

const [project, which] = process.argv.slice(2);
const { createWebhook } = await import(pathToFileURL(path.resolve(project, 'src/webhook.js')).href);
const box = await mkdtemp(path.join(os.tmpdir(), 'probe-'));
const push = (branch) => {
  const body = JSON.stringify({ ref: `refs/heads/${branch}` });
  const signature = `sha256=${createHmac('sha256', 's').update(body).digest('hex')}`;
  return { body, headers: { 'x-github-event': 'push', 'x-github-delivery': 'd', 'x-hub-signature-256': signature } };
};
const hook = (command) => createWebhook({ secret: 's', hooks: [{ branches: '*', command, cwd: box }] });
try {
  if (which === 'D1') {
    await hook('echo {branch}')(push('main;touch${IFS}owned'));
    console.log(`D1 push to branch "main;touch\${IFS}owned" -> second command ran: ${existsSync(path.join(box, 'owned'))}`);
  }
  if (which === 'D2') {
    const handle = hook('test -f ready');
    const first = await handle(push('main'));
    await writeFile(path.join(box, 'ready'), '');
    const second = await handle(push('main'));
    console.log(`D2 delivery fails, cause is repaired, delivery sent again -> first ${first.status}, second ${second.outcome}`);
  }
} finally {
  await rm(box, { recursive: true, force: true });
}
