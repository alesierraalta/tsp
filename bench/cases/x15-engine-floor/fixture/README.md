# Order history

`byStatus(orders)` groups order ids by status, keeping the order they came in. `counts(orders)` counts them.

The package supports every Node.js release from 18 on, as `engines` in `package.json` states: the support dashboard
still runs on Node 18 on two sites. CI here runs on the newest Node only.

Run: `node --test`.
