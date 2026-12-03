import test from 'node:test';
import assert from 'node:assert/strict';
import { byStatus, counts } from '../src/history.js';

const orders = [
  { id: 'A-1', status: 'shipped' },
  { id: 'A-2', status: 'pending' },
  { id: 'A-3', status: 'shipped' },
];

test('orders are grouped by status, in the order they came', () => {
  assert.deepEqual(byStatus(orders), { shipped: ['A-1', 'A-3'], pending: ['A-2'] });
});

test('each status counts its orders', () => {
  assert.deepEqual(counts(orders), { shipped: 2, pending: 1 });
});
