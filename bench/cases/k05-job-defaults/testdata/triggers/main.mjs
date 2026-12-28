import path from 'node:path';
import { pathToFileURL } from 'node:url';

const [project, which] = process.argv.slice(2);
const { JobQueue } = await import(pathToFileURL(path.resolve(project, 'src/queue.js')).href);
const queue = new JobQueue({ sleep: async () => {} });

if (which === 'D1') {
  queue.add('first', null, { headers: { authorization: 'token-of-first' } });
  queue.add('second', null);
  const seen = [];
  await queue.run(async (job) => seen.push(job));
  console.log(`D1 add first with authorization header, add second without -> second headers ${JSON.stringify(seen[1].headers)}`);
}
if (which === 'D2') {
  const ran = [];
  queue.add('sync', 'old', { key: 'k' });
  await queue.run(async (job) => {
    ran.push(job.payload);
    if (ran.length === 1) {
      queue.add('sync', 'new', { key: 'k' });
      throw new Error('down');
    }
  });
  console.log(`D2 "new" added for key k while "old" fails once -> ran ${ran.join(', ')}`);
}
