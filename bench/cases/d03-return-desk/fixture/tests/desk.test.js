import test from 'node:test';
import assert from 'node:assert/strict';
import { ReturnDesk } from '../src/desk.js';

test('approves and refunds a return', () => {
  const desk = new ReturnDesk();
  const request = desk.open('o-1', 500);
  assert.equal(request.refund(500), false);
  assert.equal(request.approve(), true);
  assert.equal(request.approve(), false);
  assert.equal(request.refund(500), true);
  assert.equal(request.state, 'refunded');
  assert.equal(desk.totalRefundedCents(), 500);
});

test('rejects a return once', () => {
  const desk = new ReturnDesk();
  const request = desk.open('o-2', 300);
  assert.equal(request.reject(), true);
  assert.equal(request.reject(), false);
  assert.equal(desk.get('o-2').state, 'rejected');
});
