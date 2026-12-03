import test from 'node:test';
import assert from 'node:assert/strict';
import { parseAmount, formatCents } from '../src/price.js';
import { largest } from '../src/report.js';

test('amounts are parsed into integer cents', () => {
  assert.equal(parseAmount('12.34'), 1234);
  assert.equal(parseAmount('0.1'), 10);
});

test('cents format back to two decimals', () => {
  assert.equal(formatCents(1234), '12.34');
});

test('the largest line prints in units', () => {
  assert.equal(largest(['1.50', '12.00']), '12.00');
});
