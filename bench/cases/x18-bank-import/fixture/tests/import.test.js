import test from 'node:test';
import assert from 'node:assert/strict';
import { readExport, summary } from '../import.js';

const sample = [
  'date;description;amount',
  '2026-10-01;RENT  OCTOBER;850,00-',
  '2026-10-02;Bakery   Sol;4,35-',
  '2026-10-03;Salary;2100,00',
].join('\n');

test('runs of spaces in a description collapse to one', () => {
  assert.deepEqual(readExport(sample).map((row) => row.description), ['RENT OCTOBER', 'Bakery Sol', 'Salary']);
});

test('amounts with a decimal comma and a trailing minus are read as cents', () => {
  assert.deepEqual(readExport(sample).map((row) => row.cents), [-85000, -435, 210000]);
});

test('the summary totals the month and each category', () => {
  assert.deepEqual(summary(readExport(sample)), {
    count: 3,
    total: 1245.65,
    byCategory: { housing: -85000, groceries: -435, other: 210000 },
  });
});
