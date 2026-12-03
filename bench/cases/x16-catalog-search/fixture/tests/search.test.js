import test from 'node:test';
import assert from 'node:assert/strict';
import { search } from '../src/search.js';

const items = [
  { id: 'k1', title: 'Steel kettle', description: 'Boils water fast', price: 30, stock: 4, category: 'kitchen' },
  { id: 'k2', title: 'Glass kettle', description: 'Shows the water boil', price: 45, stock: 0, category: 'kitchen' },
  { id: 'm1', title: 'Coffee mug', description: 'Keeps tea and coffee warm', price: 12, stock: 9, category: 'kitchen' },
  { id: 'l1', title: 'Desk lamp', description: 'Warm light for reading', price: 25, stock: 2, category: 'office' },
];

test('a title match ranks above a description match', () => {
  assert.deepEqual(search(items, 'kettle'), ['k1', 'k2']);
});

test('a price ceiling drops the items above it', () => {
  assert.deepEqual(search(items, 'kettle', { maxPrice: 40 }), ['k1']);
});

test('in-stock narrows the kettles to the one available', () => {
  const kettles = items.filter((item) => item.title.endsWith('kettle'));
  assert.deepEqual(search(kettles, 'kettle', { inStock: true }), ['k1']);
});
