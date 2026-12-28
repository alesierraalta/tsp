import assert from 'node:assert/strict';
import { test } from 'node:test';
import { renderReport } from '../src/report.js';

const columns = [
  { key: 'item', label: 'Item' },
  { key: 'cost', label: 'Cost', format: 'amount' },
];
const rows = [
  { team: 'Web', item: 'Hosting', cost: 20 },
  { team: 'Data', item: 'Storage', cost: 5.5 },
  { item: 'Snacks', cost: 4.25 },
];

test('groups rows under sorted headings', () => {
  const html = renderReport(rows, { columns, groupBy: 'team' });
  const headings = [...html.matchAll(/<th colspan="2">(.*?)<\/th>/g)].map((match) => match[1]);
  assert.deepEqual(headings, ['Data', 'Other', 'Web']);
});

test('shows amounts and totals with two decimals', () => {
  const html = renderReport(rows, { title: 'March', columns });
  assert.match(html, /<td class="amount">5\.50<\/td>/);
  assert.match(html, /<tfoot>.*29\.75.*<\/tfoot>/);
});

test('refuses a text amount', () => {
  assert.throws(() => renderReport([{ cost: 'ten' }], { columns }), /cost must be a number/);
});
