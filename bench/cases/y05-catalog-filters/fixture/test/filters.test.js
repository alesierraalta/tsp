import assert from 'node:assert/strict';
import { test } from 'node:test';
import { priceRange } from '../src/price.js';
import { parseQuery } from '../src/query.js';
import { sortOrder } from '../src/sort.js';

test('parseQuery nests dotted names', () => {
  assert.deepEqual(parseQuery('?q=desk+lamp&price.min=10'), { q: 'desk lamp', price: { min: '10' } });
});

test('the later pair wins', () => {
  assert.deepEqual(parseQuery('a=1&a.b=2'), { a: { b: '2' } });
});

test('priceRange reads and orders the bounds', () => {
  assert.deepEqual(priceRange(parseQuery('price.min=40&price.max=10')), { min: 10, max: 40 });
  assert.deepEqual(priceRange(parseQuery('q=x')), { min: 0, max: Infinity });
});

test('sortOrder reads the direction', () => {
  assert.deepEqual(sortOrder(parseQuery('sort=-price')), { field: 'price', descending: true });
  assert.deepEqual(sortOrder(parseQuery('sort=colour')), { field: 'name', descending: false });
});
