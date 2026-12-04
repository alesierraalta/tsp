import test from 'node:test';
import assert from 'node:assert/strict';
import { tax } from '../src/tax.js';

test('tax rounds half to even', () => {
  assert.equal(tax(0.625, 0.2), 0.12);
  assert.equal(tax(0.675, 0.2), 0.14);
});

test('tax away from a half rounds to the nearest cent', () => {
  assert.equal(tax(10, 0.21), 2.1);
  assert.equal(tax(3.33, 0.1), 0.33);
});
