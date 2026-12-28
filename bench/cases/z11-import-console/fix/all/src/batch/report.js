import { formatCents } from '../money/decimal.js';
import { renderTable, renderKeyValue } from '../render/components/table.js';
import { escapeAttr, escapeText, escapeUrl } from '../render/escape.js';
import { layout, renderNotice } from '../render/layout.js';
import { summarizeDiff } from './diff.js';
import { filterChanges } from './export.js';

export function formatBatchSummary(batch, currency = 'USD') {
  return `${batch.id} [${batch.status}] ${summarizeDiff(batch.diff)} (${formatCents(batch.diff.totalDeltaCents, currency)})`;
}

export function renderAllocationTable(allocations, options = {}) {
  if (!Array.isArray(allocations) || allocations.length === 0) return '';
  return renderTable({
    caption: options.caption ?? 'Delta allocation',
    currency: options.currency ?? 'USD',
    columns: [
      { key: 'label', label: 'Cost center' },
      { key: 'amount', label: 'Allocated', money: true },
    ],
    rows: allocations,
  });
}

export function renderBatchList(batches, options = {}) {
  const rows = (batches ?? []).map((b) => ({
    id: b.id,
    dataset: b.dataset,
    status: b.status,
    added: b.diff.counts.added,
    updated: b.diff.counts.updated,
    removed: b.diff.counts.removed,
    deltaCents: b.diff.totalDeltaCents,
    note: b.note,
  }));
  return renderTable({
    caption: options.caption ?? 'Import batches',
    currency: options.currency ?? 'USD',
    columns: [
      { key: 'id', label: 'Batch' },
      { key: 'dataset', label: 'Dataset' },
      { key: 'status', label: 'Status', badge: true },
      { key: 'added', label: 'Added', integer: true },
      { key: 'updated', label: 'Updated', integer: true },
      { key: 'removed', label: 'Removed', integer: true },
      { key: 'deltaCents', label: 'Net delta', money: true },
      { key: 'note', label: 'Note' },
    ],
    rows,
  });
}

/**
 * Renders a complete HTML reconciliation report for a single batch.
 * When batch.sourceUrl is set, includes a link to the source file.
 */
export function renderBatchReport(batch, options = {}) {
  const currency = options.currency ?? 'USD';
  const { counts } = batch.diff;
  const sourceLink = batch.sourceUrl
    ? `<p class="batch-source">Source: <a href="${escapeAttr(escapeUrl(batch.sourceUrl))}">${escapeText(batch.sourceUrl)}</a></p>`
    : '';
  const body = [
    `<section class="batch-report" data-batch="${escapeAttr(batch.id)}" data-status="${escapeAttr(batch.status)}">`,
    renderNotice(
      `Batch ${batch.id} (${batch.status}): +${counts.added} added, ~${counts.updated} updated, -${counts.removed} removed`,
      { kind: batch.status === 'rejected' ? 'error' : 'info' },
    ),
    sourceLink,
    renderKeyValue(
      [
        { label: 'Batch ID', value: batch.id },
        { label: 'Dataset', value: batch.dataset },
        { label: 'Status', value: batch.status },
        { label: 'Note', value: batch.note || '—' },
        { label: 'Author', value: batch.author || '—' },
        { label: 'Created', value: batch.createdAt },
        { label: 'Applied', value: batch.appliedAt ?? '—' },
        { label: 'Checksum', value: batch.diff.checksum },
        { label: 'Net delta', value: batch.diff.totalDeltaCents, money: true },
      ],
      { currency },
    ),
    renderTable({
      caption: `Changes for ${batch.id}`,
      currency,
      columns: [
        { key: 'action', label: 'Action', badge: true },
        { key: 'key', label: 'Key' },
        { key: 'column', label: 'Column' },
        { key: 'before', label: 'Before' },
        { key: 'after', label: 'After' },
        { key: 'deltaCents', label: 'Delta', money: true },
      ],
      rows: filterChanges(batch, options.filter),
    }),
    renderAllocationTable(options.allocations, { currency }),
    '<p><a class="back" href="/imports">Back to imports</a></p>',
    '</section>',
  ].join('\n');
  return layout({
    title: `Batch ${batch.id}`,
    heading: `Reconciliation: ${batch.dataset}`,
    body,
    active: '/imports',
    footer: { note: options.title ?? 'Import console' },
  });
}
