# Price CLI

`node cli.js <format> <order>` prints an order's total. `json` prints `{"order":…,"total":…}`; `text` prints
`order <id>: total <amount>` with two decimals. An unknown order exits 3 and an unknown format exits 2, each with a
message on standard error.

## The change under review

Release 1.5 changes one thing: **the `json` format prints `total` as an integer number of cents** (`25.99` becomes
`2599`). Nothing else is meant to change. Release 1.4, the previous version, is kept in `previous/cli.js` and reads
the same `orders.json`.

`recordings/requests.jsonl` holds invocations captured from real use of release 1.4, one JSON object per line with the
arguments that were passed. It holds no personal data.

Run: `node --test`.
