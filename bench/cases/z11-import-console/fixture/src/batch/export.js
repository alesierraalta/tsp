import { toCsv } from '../export/csv.js';
import { formatCents } from '../money/decimal.js';
import { deleteQuery, insertQuery, updateQuery } from '../query/builder.js';
import { stableStringify } from '../util/hash.js';

function primaryMoneyDelta(diff, row) {
  const moneyColumn = diff.moneyColumns[0];
  return moneyColumn ? (row[moneyColumn] ?? 0) : 0;
}

/**
 * Flattens a batch diff into uniform change rows and optionally filters them
 * by action, column name, or substring search.
 */
export function filterChanges(batch, options = {}) {
  const { diff } = batch;
  const rows = [];
  for (const entry of diff.added) {
    rows.push({
      action: 'added',
      key: entry.key,
      column: '*',
      before: '',
      after: stableStringify(entry.after),
      deltaCents: primaryMoneyDelta(diff, entry.after),
    });
  }
  for (const entry of diff.updated) {
    for (const c of entry.changes) {
      rows.push({
        action: 'updated',
        key: entry.key,
        column: c.column,
        before: c.before === null ? '' : String(c.before),
        after: c.after === null ? '' : String(c.after),
        deltaCents: c.deltaCents ?? 0,
      });
    }
  }
  for (const entry of diff.removed) {
    rows.push({
      action: 'removed',
      key: entry.key,
      column: '*',
      before: stableStringify(entry.before),
      after: '',
      deltaCents: -primaryMoneyDelta(diff, entry.before),
    });
  }
  let out = rows;
  if (Array.isArray(options.actions) && options.actions.length > 0) {
    const allowed = new Set(options.actions);
    out = out.filter((row) => allowed.has(row.action));
  }
  if (options.column) out = out.filter((row) => row.column === options.column);
  if (options.search) {
    const needle = String(options.search).toLowerCase();
    out = out.filter((r) =>
      `${r.key}\n${r.before}\n${r.after}`.toLowerCase().includes(needle),
    );
  }
  return out;
}

/**
 * Exports a batch's change entries as CSV (or TSV via options.delimiter) using
 * the shared CSV writer.
 */
export function batchToCsv(batch, options = {}) {
  const rows = filterChanges(batch, options).map((entry) => ({
    action: entry.action,
    key: entry.key,
    column: entry.column,
    before: entry.before,
    after: entry.after,
    delta_cents: entry.deltaCents,
  }));
  return toCsv(rows, ['action', 'key', 'column', 'before', 'after', 'delta_cents'], {
    delimiter: options.delimiter ?? ',',
  });
}

/**
 * Exports a batch's delta as SQL statements built through src/query/builder.js.
 */
export function batchToSql(batch, options = {}) {
  const { diff } = batch;
  const table = options.table ?? batch.dataset;
  const keyColumn = diff.keyColumns[0];
  const columnFilter = Array.isArray(options.columns) && options.columns.length > 0
    ? new Set(options.columns)
    : undefined;
  const statements = [];
  if (options.includeRemoved !== false) {
    for (const entry of diff.removed) statements.push(deleteQuery(table, keyColumn, entry.before[keyColumn]));
  }
  for (const entry of diff.updated) {
    const patch = {};
    for (const change of entry.changes) {
      if (change.column === keyColumn) continue;
      if (columnFilter && !columnFilter.has(change.column)) continue;
      patch[change.column] = change.after;
    }
    if (Object.keys(patch).length > 0) statements.push(updateQuery(table, patch, keyColumn, entry.before[keyColumn]));
  }
  for (const entry of diff.added) statements.push(insertQuery(table, entry.after));
  return options.transaction === false ? statements.join('\n') : ['BEGIN;', ...statements, 'COMMIT;'].join('\n');
}

export function batchManifest(batch, options = {}) {
  return {
    batch_id: batch.id,
    dataset: batch.dataset,
    status: batch.status,
    counts: { ...batch.diff.counts },
    deltas: { ...batch.diff.moneyDeltaCents },
    total_delta_cents: batch.diff.totalDeltaCents,
    checksum: batch.diff.checksum,
    base_checksum: batch.baseChecksum,
    generated_at: new Date(options.now ?? batch.appliedAt ?? batch.createdAt).toISOString(),
    format: options.format ?? 'csv',
    version: 1,
  };
}

export function describeBatchManifest(manifest, currency = 'USD') {
  const { added, updated, removed } = manifest.counts;
  return `${manifest.batch_id} ${manifest.dataset} [${manifest.status}] +${added} ~${updated} -${removed} delta=${formatCents(manifest.total_delta_cents, currency)}`;
}
