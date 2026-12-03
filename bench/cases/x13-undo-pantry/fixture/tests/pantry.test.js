import test from 'node:test';
import assert from 'node:assert/strict';
import { count, createPantry, shelf, stock, undo, use } from '../src/pantry.js';

test('stocking and using change the count of an item', () => {
  const pantry = createPantry();
  assert.equal(stock(pantry, 'rice', 3), true);
  assert.equal(use(pantry, 'rice', 1), true);
  assert.equal(count(pantry, 'rice'), 2);
});

test('using more than is held is refused and changes nothing', () => {
  const pantry = createPantry();
  stock(pantry, 'rice', 1);
  assert.equal(use(pantry, 'rice', 2), false);
  assert.deepEqual(shelf(pantry), [['rice', 1]]);
});

test('undo reverts the most recent change', () => {
  const pantry = createPantry();
  stock(pantry, 'rice', 2);
  stock(pantry, 'beans', 1);
  assert.equal(undo(pantry), true);
  assert.deepEqual(shelf(pantry), [['rice', 2]]);
});

test('undo with nothing left to undo answers false', () => {
  assert.equal(undo(createPantry()), false);
});
