# Staged batches and reconciliation

`src/batch` adds staged CSV imports, diffing, reconciliation, transactional exports, and rollback on
top of the existing `Dataset`, money, export, and render modules. All public methods are exposed
through `createPipeline()` in `src/pipeline.js`.

## Workflow

1. `pipeline.stageCsv(name, csvText, meta)` validates the CSV with `loadDataset`, computes a
   deterministic diff against the currently loaded dataset (`diffDatasets`), captures a snapshot for
   rollback, and stores a `pending` batch.
   Optional metadata: `id`, `note`, `author`, `sourceUrl`, `limit`, `allowUnknown`, `delimiter`.
2. `pipeline.reconcileBatch(batchId, expectedTotalCents, options)` compares the batch's net money
   delta against an expected integer cent amount and optionally allocates that delta across
   cost-center `weights` using `shareTable`.
3. `pipeline.applyBatch(batchId, options)` applies a `pending` batch (removals, updates, then
   additions). It computes `datasetDigest(currentDataset)` and refuses to apply a stale batch if any
   row or money total changed since staging (`ImportError` with code `stale_batch`), unless
   `options.force` is `true`.
4. `pipeline.rejectBatch(batchId, reason)` marks a `pending` batch as `rejected` without touching
   the dataset.
5. `pipeline.rollbackBatch(batchId)` restores the dataset to the exact rows and money totals it held
   before the most recently applied batch for that dataset was staged. If the dataset did not exist
   when staged, rollback removes it from the pipeline.

## Diff and digest (`src/batch/diff.js`)

- `diffDatasets(current, incoming)` classifies rows into `added`, `updated`, `removed`, and
  `unchanged` using each dataset's canonical key (`Dataset.keyOf`). Money deltas are accumulated in
  integer cents via `addCents` and `subtractCents`.
- `datasetDigest(dataset)` returns a content digest so callers can detect whether any row or money
  total changed after a batch was staged.
- `summarizeDiff(diff)`, `diffChecksum(diff)`, `hasChanges(diff)`, `changedColumns(diff)`, and
  `moneyChangesByKey(diff, column)` provide summaries and per-key breakdowns.

## Exports (`src/batch/export.js`)

- `filterChanges(batch, options)` flattens added, updated, and removed entries into uniform change
  rows and filters by `actions`, `column`, or substring `search` over `key`, `before`, and `after`.
- `batchToCsv(batch, options)` writes change rows through `src/export/csv.js`.
- `batchToSql(batch, options)` emits `DELETE`, `UPDATE`, and `INSERT` statements built through
  `src/query/builder.js`, wrapped in `BEGIN;` / `COMMIT;` unless `options.transaction === false`.
- `batchManifest(batch, options)` and `describeBatchManifest(manifest, currency)` produce a
  reconciliation manifest summarizing counts, deltas, and checksums.

## HTML report (`src/batch/report.js`)

- `renderBatchReport(batch, options)` renders a full HTML reconciliation page with the shared
  layout, notice banner, metadata table, change table, and optional allocation table. When
  `batch.sourceUrl` is set, the report includes a link to that source file using the console's URL
  and attribute escaping helpers from `src/render/escape.js`.
- `renderBatchList(batches, options)` renders a summary table of staged and completed batches.
- `renderAllocationTable(allocations, options)` and `formatBatchSummary(batch, currency)` format
  allocation breakdowns and plain-text summaries.
