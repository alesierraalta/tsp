import { addCents, subtractCents, sumCents } from '../money/decimal.js';
import { schemaError } from '../util/errors.js';
import { fingerprint, stableStringify } from '../util/hash.js';
import { compareText } from '../util/text.js';

function indexByKey(dataset) {
  const index = new Map();
  if (!dataset) return index;
  for (const row of dataset.all()) index.set(dataset.keyOf(row), row);
  return index;
}

/**
 * Computes a content digest for a dataset so callers can detect whether any
 * row or money total changed after a batch was staged.
 */
export function datasetDigest(dataset) {
  if (!dataset) return 'empty';
  const rows = dataset
    .all()
    .map((row) => ({ key: dataset.keyOf(row), row }))
    .sort((left, right) => compareText(left.key, right.key))
    .map((entry) => stableStringify(entry.row));
  return fingerprint([dataset.schema.name, ...rows]);
}

/**
 * Compares two datasets sharing the same schema and returns added, updated,
 * and removed rows along with per-column integer cent deltas.
 */
export function diffDatasets(current, incoming) {
  if (!incoming?.schema) throw new TypeError('diffDatasets requires an incoming dataset');
  if (current && current.schema.name !== incoming.schema.name) {
    throw schemaError(`cannot diff ${current.schema.name} against ${incoming.schema.name}`);
  }
  const { schema } = incoming;
  const moneyColumns = schema.columns.filter((c) => c.type === 'money').map((c) => c.name);
  const currentIndex = indexByKey(current);
  const incomingIndex = indexByKey(incoming);
  const added = [];
  const updated = [];
  const removed = [];
  let unchanged = 0;
  const moneyDeltaCents = Object.fromEntries(moneyColumns.map((name) => [name, 0]));

  for (const [key, inRow] of incomingIndex) {
    const curRow = currentIndex.get(key);
    if (!curRow) {
      added.push({ key, after: { ...inRow } });
      for (const col of moneyColumns) moneyDeltaCents[col] = addCents(moneyDeltaCents[col], inRow[col] ?? 0);
      continue;
    }
    const changes = [];
    const deltas = {};
    for (const column of schema.columns) {
      const before = curRow[column.name];
      const after = inRow[column.name];
      if ((before ?? null) === (after ?? null)) continue;
      const entry = { column: column.name, before: before ?? null, after: after ?? null };
      if (column.type === 'money') {
        const deltaCents = subtractCents(after ?? 0, before ?? 0);
        entry.deltaCents = deltaCents;
        deltas[column.name] = deltaCents;
        moneyDeltaCents[column.name] = addCents(moneyDeltaCents[column.name], deltaCents);
      }
      changes.push(entry);
    }
    if (changes.length === 0) unchanged += 1;
    else updated.push({ key, before: { ...curRow }, after: { ...inRow }, changes, deltas });
  }

  for (const [key, curRow] of currentIndex) {
    if (incomingIndex.has(key)) continue;
    removed.push({ key, before: { ...curRow } });
    for (const col of moneyColumns) moneyDeltaCents[col] = subtractCents(moneyDeltaCents[col], curRow[col] ?? 0);
  }

  const byKey = (left, right) => compareText(left.key, right.key);
  added.sort(byKey);
  updated.sort(byKey);
  removed.sort(byKey);

  const diff = {
    dataset: schema.name,
    keyColumns: [...schema.key],
    moneyColumns,
    added,
    updated,
    removed,
    unchanged,
    counts: {
      added: added.length,
      updated: updated.length,
      removed: removed.length,
      unchanged,
      current: currentIndex.size,
      incoming: incomingIndex.size,
    },
    moneyDeltaCents,
    totalDeltaCents: sumCents(Object.values(moneyDeltaCents)),
  };
  diff.checksum = diffChecksum(diff);
  return diff;
}

export function diffChecksum(diff) {
  return fingerprint([
    diff.dataset,
    stableStringify(diff.counts),
    stableStringify(diff.moneyDeltaCents),
    stableStringify(diff.added),
    stableStringify(diff.updated),
    stableStringify(diff.removed),
  ]);
}

export function hasChanges(diff) {
  return diff.added.length > 0 || diff.updated.length > 0 || diff.removed.length > 0;
}

export function summarizeDiff(diff) {
  const { added, updated, removed, unchanged } = diff.counts;
  return `${diff.dataset}: +${added} ~${updated} -${removed} =${unchanged} delta=${diff.totalDeltaCents} cents`;
}

export function changedColumns(diff) {
  const names = new Set();
  for (const entry of diff.updated) for (const change of entry.changes) names.add(change.column);
  return [...names].sort();
}

export function moneyChangesByKey(diff, column) {
  const moneyColumn = column ?? diff.moneyColumns[0];
  if (!moneyColumn) return [];
  const rows = [];
  for (const e of diff.added) {
    const afterCents = e.after[moneyColumn] ?? 0;
    rows.push({ key: e.key, action: 'added', beforeCents: 0, afterCents, deltaCents: afterCents });
  }
  for (const e of diff.updated) {
    if (!(moneyColumn in e.deltas)) continue;
    rows.push({
      key: e.key,
      action: 'updated',
      beforeCents: e.before[moneyColumn] ?? 0,
      afterCents: e.after[moneyColumn] ?? 0,
      deltaCents: e.deltas[moneyColumn],
    });
  }
  for (const e of diff.removed) {
    const beforeCents = e.before[moneyColumn] ?? 0;
    rows.push({ key: e.key, action: 'removed', beforeCents, afterCents: 0, deltaCents: -beforeCents });
  }
  return rows.sort((a, b) => Math.abs(b.deltaCents) - Math.abs(a.deltaCents) || compareText(a.key, b.key));
}
