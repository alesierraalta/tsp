import test from 'node:test';
import assert from 'node:assert/strict';
import { summarizeOrder } from '../src/order.js';

test('spreads a discount over two lines', () => {
  const order = summarizeOrder(
    [
      { sku: 'pen', unitCents: 100, quantity: 3 },
      { sku: 'pad', unitCents: 700, quantity: 1 },
    ],
    100,
  );
  assert.deepEqual(order.lines.map((line) => line.discountCents), [30, 70]);
  assert.equal(order.paidCents, 900);
  assert.equal(order.points, 9);
});

test('prices an order without a discount', () => {
  const order = summarizeOrder([{ sku: 'pen', unitCents: 200, quantity: 1 }]);
  assert.equal(order.paidCents, 200);
  assert.equal(order.points, 2);
});
