# job-queue

A small in-process queue for background jobs with retries.

```js
import { JobQueue } from './src/queue.js';

const queue = new JobQueue({ defaults: { retries: 3 } });
queue.add('sync-account', { id: 7 }, { key: 'account-7', headers: { 'x-source': 'import' } });
const report = await queue.run(async (job) => send(job.payload, job.headers));
```

## Options

| Option | Default | Meaning |
| --- | --- | --- |
| `retries` | 2 | how many times a failed job is tried again |
| `backoff` | `{ baseMs: 100, maxMs: 5000 }` | wait before a retry: `baseMs`, doubling each time, at most `maxMs` |
| `headers` | `{ 'x-client': 'job-queue' }` | passed to the handler with the job |

Options given to `add` override the queue's defaults; `headers` and `backoff` are merged key
by key. Unknown options are errors.

## Keys

A job may have a `key`. At most one job per key waits in the queue: the one added last.
`run` resolves once nothing is waiting, and reports the names of the jobs that finished and
of those that used up their retries.
