import test from 'node:test';
import assert from 'node:assert/strict';
import { formatExpense } from '../src/app.js';

test('formatExpense formats valid title and amount', () => {
  assert.equal(formatExpense('Lunch', 12.5), 'Lunch: $12.50');
});

test('formatExpense rejects empty title or non-positive amount', () => {
  assert.throws(() => formatExpense('', 10));
  assert.throws(() => formatExpense('Lunch', 0));
});
