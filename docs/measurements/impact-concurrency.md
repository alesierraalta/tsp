# `tsp impact` concurrency measurement

Command (run in `/home/ale/documents/projects/rdd-plus` against `.codegraph/codegraph.db`):

```sh
tsp impact --base d53edb18~3 --json
```

- **Before** (sequential `codegraph callers --json` queries):
  - Runs: 4.15s, 3.59s, 6.52s
  - Median: **4.15s**
- **After** (bounded worker pool, `min(runtime.NumCPU(), 8)`):
  - Runs: 2.14s, 1.87s, 1.83s
  - Median: **1.87s**
- **Output equivalence**: `diff -u before.json after.json` produced no differences (byte-identical).
