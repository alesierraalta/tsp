import test from 'node:test';
import assert from 'node:assert/strict';
import { createPipeline, SAMPLE_ITEMS } from '../src/pipeline.js';
import { loadDataset } from '../src/etl/loader.js';
import {
  changedColumns,
  datasetDigest,
  diffDatasets,
  hasChanges,
  moneyChangesByKey,
  summarizeDiff,
} from '../src/batch/diff.js';
import { BatchJournal } from '../src/batch/journal.js';
import {
  batchManifest,
  batchToCsv,
  batchToSql,
  describeBatchManifest,
  filterChanges,
} from '../src/batch/export.js';
import {
  formatBatchSummary,
  renderAllocationTable,
  renderBatchList,
  renderBatchReport,
} from '../src/batch/report.js';
import { ImportError } from '../src/util/errors.js';

const UPDATED_ITEMS = [
  'sku,title,category,amount,stock,updated_at',
  'SKU-1,Desk lamp,lighting,145.50,4,2026-01-05',
  'SKU-3,Bookshelf,storage,210.00,2,2026-01-08',
].join('\n');

const ADDED_ITEM = [
  'sku,title,category,amount,stock,updated_at',
  'SKU-1,Desk lamp,lighting,120.50,4,2026-01-05',
  'SKU-2,Chair,seating,89.00,12,2026-01-06',
  'SKU-3,Stool,seating,45.00,6,2026-01-08',
].join('\n');

function seedPipeline() {
  const pipeline = createPipeline({ now: Date.UTC(2026, 2, 1) });
  pipeline.importCsv('items', SAMPLE_ITEMS);
  return pipeline;
}

test('diffDatasets reports added, updated, removed and unchanged rows', () => {
  const current = loadDataset('items', SAMPLE_ITEMS).dataset;
  const incoming = loadDataset('items', UPDATED_ITEMS).dataset;
  const diff = diffDatasets(current, incoming);

  assert.deepEqual(diff.counts, {
    added: 1,
    updated: 1,
    removed: 1,
    unchanged: 0,
    current: 2,
    incoming: 2,
  });
  assert.equal(diff.moneyDeltaCents.amount, 14600);
  assert.equal(diff.totalDeltaCents, 14600);
  assert.equal(hasChanges(diff), true);
  assert.deepEqual(changedColumns(diff), ['amount']);
  assert.match(summarizeDiff(diff), /^items: \+1 ~1 -1 =0 delta=14600 cents$/);
  assert.equal(moneyChangesByKey(diff)[0].key, 'sku-3');

  const same = diffDatasets(current, current);
  assert.equal(hasChanges(same), false);
  assert.equal(same.counts.unchanged, 2);
});

test('diffDatasets refuses datasets with different schemas', () => {
  const items = loadDataset('items', SAMPLE_ITEMS).dataset;
  const orders = loadDataset('orders', 'order_id,customer,total,status,placed_at\nO-1,a@example.com,10.00,paid,2026-01-01').dataset;
  assert.throws(() => diffDatasets(items, orders), /cannot diff items against orders/);
  assert.equal(datasetDigest(undefined), 'empty');
});

test('pipeline stages, applies and lists a batch', () => {
  const pipeline = seedPipeline();
  const staged = pipeline.stageCsv('items', UPDATED_ITEMS, {
    note: 'March catalog update',
    author: 'sam',
    sourceUrl: 'https://files.example.com/catalog/march.csv',
  });
  assert.equal(staged.id, 'batch_0001');
  assert.equal(staged.status, 'pending');
  assert.equal(pipeline.datasetOf('items').count(), 2);

  const applied = pipeline.applyBatch(staged.id);
  assert.equal(applied.status, 'applied');
  assert.equal(pipeline.datasetOf('items').get('SKU-1').amount, 14550);
  assert.equal(pipeline.datasetOf('items').get('SKU-2'), undefined);
  assert.equal(pipeline.datasetOf('items').get('SKU-3').amount, 21000);
  assert.equal(pipeline.listBatches({ dataset: 'items', status: 'applied' }).length, 1);
  assert.equal(pipeline.batchOf(staged.id).status, 'applied');
  assert.equal(pipeline.history.length, 2);
});

test('pipeline refuses a stale batch after rows are added', () => {
  const pipeline = seedPipeline();
  const staged = pipeline.stageCsv('items', UPDATED_ITEMS);
  pipeline.importCsv('items', ADDED_ITEM);

  assert.throws(
    () => pipeline.applyBatch(staged.id),
    (error) => error instanceof ImportError && error.code === 'stale_batch',
  );
  assert.equal(pipeline.batchOf(staged.id).status, 'pending');
});

test('pipeline rejects a pending batch without changing the dataset', () => {
  const pipeline = seedPipeline();
  const staged = pipeline.stageCsv('items', UPDATED_ITEMS);
  const rejected = pipeline.rejectBatch(staged.id, 'wrong vendor file');
  assert.equal(rejected.status, 'rejected');
  assert.equal(rejected.rejectionReason, 'wrong vendor file');
  assert.equal(pipeline.datasetOf('items').total('amount'), 20950);
  assert.throws(() => pipeline.applyBatch(staged.id), /expected pending/);
});

test('pipeline rolls back added rows to the pre-batch count', () => {
  const pipeline = seedPipeline();
  const staged = pipeline.stageCsv('items', ADDED_ITEM, { note: 'add stool' });
  pipeline.applyBatch(staged.id);
  assert.equal(pipeline.datasetOf('items').count(), 3);
  assert.ok(pipeline.datasetOf('items').get('SKU-3'));

  const rolled = pipeline.rollbackBatch(staged.id);
  assert.equal(rolled.status, 'rolled_back');
  assert.equal(pipeline.datasetOf('items').count(), 2);
  assert.equal(pipeline.datasetOf('items').get('SKU-3'), undefined);
  assert.equal(pipeline.datasetOf('items').total('amount'), 20950);
});

test('pipeline rolls back a batch on a newly created dataset', () => {
  const pipeline = createPipeline({ now: Date.UTC(2026, 2, 1) });
  const staged = pipeline.stageCsv('items', SAMPLE_ITEMS);
  pipeline.applyBatch(staged.id);
  assert.equal(pipeline.datasetOf('items').count(), 2);

  pipeline.rollbackBatch(staged.id);
  assert.throws(() => pipeline.datasetOf('items'), /has not been imported/);
});

test('rollback enforces newest-first order and reconciliation allocates delta', () => {
  const pipeline = seedPipeline();
  const first = pipeline.stageCsv('items', ADDED_ITEM);
  pipeline.applyBatch(first.id);
  const withMore = `${ADDED_ITEM}\nSKU-4,Mug,kitchen,15.00,10,2026-01-09`;
  const second = pipeline.stageCsv('items', withMore);
  pipeline.applyBatch(second.id);

  assert.throws(
    () => pipeline.rollbackBatch(first.id),
    (error) => error instanceof ImportError && error.code === 'rollback_order',
  );

  const rec = pipeline.reconcileBatch(first.id, 4500, {
    weights: [1, 2],
    labels: ['warehouse', 'retail'],
  });
  assert.equal(rec.balanced, true);
  assert.equal(rec.varianceCents, 0);
  assert.equal(rec.allocations.reduce((sum, entry) => sum + entry.amount, 0), 4500);

  const journal = new BatchJournal();
  assert.throws(() => journal.get('batch_9999'), /not found/);
});

test('batch exports produce csv, tsv, sql and manifest outputs', () => {
  const pipeline = seedPipeline();
  const staged = pipeline.stageCsv('items', UPDATED_ITEMS, { note: "O'Brien import" });
  const csv = pipeline.exportBatch(staged.id, 'csv');
  assert.match(csv, /^action,key,column,before,after,delta_cents/);
  assert.match(csv, /added,sku-3/);
  assert.match(pipeline.exportBatch(staged.id, 'tsv'), /\t/);

  const sql = pipeline.exportBatch(staged.id, 'sql');
  assert.match(sql, /^BEGIN;/);
  assert.match(sql, /DELETE FROM "items" WHERE "sku" = 'SKU-2';/);
  assert.match(sql, /UPDATE "items" SET /);
  assert.match(sql, /INSERT INTO "items" /);
  assert.match(sql, /COMMIT;$/);

  const filtered = filterChanges(staged, { actions: ['updated'], column: 'amount' });
  assert.equal(filtered.length, 1);
  assert.equal(filtered[0].deltaCents, 2500);

  const manifest = pipeline.exportBatch(staged.id, 'manifest');
  assert.equal(manifest.batch_id, 'batch_0001');
  assert.equal(manifest.total_delta_cents, 14600);
  assert.match(describeBatchManifest(manifest), /\+1 ~1 -1/);
  assert.equal(batchManifest(staged).version, 1);
  assert.match(batchToCsv(staged, { actions: ['removed'] }), /removed,sku-2/);
  assert.equal(batchToSql(staged, { includeRemoved: false, transaction: false }).includes('DELETE'), false);
  assert.throws(() => pipeline.exportBatch(staged.id, 'xml'), /unknown batch format/);
});

test('batch report and list render html summaries and benign source links', () => {
  const pipeline = seedPipeline();
  const staged = pipeline.stageCsv('items', UPDATED_ITEMS, {
    note: 'Q1 <adjustment>',
    author: 'sam',
    sourceUrl: 'https://files.example.com/q1.csv',
  });
  const html = pipeline.batchPage(staged.id, {
    allocations: [{ label: 'warehouse', amount: 14600 }],
  });
  assert.match(html, /<title>Batch batch_0001<\/title>/);
  assert.match(html, /href="https:\/\/files\.example\.com\/q1\.csv"/);
  assert.match(html, /Q1 &lt;adjustment&gt;/);
  assert.match(html, /\$146\.00/);
  assert.match(html, /warehouse/);

  assert.match(formatBatchSummary(staged), /batch_0001 \[pending\]/);
  assert.match(renderBatchList([staged]), /batch_0001/);
  assert.equal(renderAllocationTable([]), '');
  assert.match(renderBatchReport(staged), /Back to imports/);
});
