# hook-runner

Runs local commands when a repository host reports a push.

```js
import { createWebhook } from './src/webhook.js';

const handle = createWebhook({
  secret: process.env.HOOK_SECRET,
  hooks: [{ branches: 'release/*', command: './deploy.sh {branch}', cwd: '/srv/app' }],
});
const { status, outcome, results } = await handle({ headers, body });
```

`headers` are the request headers with lowercase names and `body` is the raw request body.

## Behaviour

- The request must be signed: `x-hub-signature-256` holds the HMAC-SHA256 of the body.
- Only `push` events for branches are acted on. Tags and branch deletions are ignored.
- In `branches`, `*` matches any run of characters except `/`.
- `{branch}` in a command stands for the name of the pushed branch.
- Matching hooks run one after another, in the order they are listed.
- Each delivery (`x-github-delivery`) runs its hooks once. A delivery with a failed command
  is not counted, so sending it again runs its hooks again.
