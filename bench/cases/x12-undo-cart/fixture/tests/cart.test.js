import test from 'node:test';
import assert from 'node:assert/strict';
import { add, createCart, lines, quantity, remove, undo } from '../src/cart.js';

test('adding and removing change the quantity of a line', () => {
  const cart = createCart();
  assert.equal(add(cart, 'apple', 3), true);
  assert.equal(remove(cart, 'apple', 1), true);
  assert.equal(quantity(cart, 'apple'), 2);
});

test('a removal larger than the line is refused and changes nothing', () => {
  const cart = createCart();
  add(cart, 'apple', 1);
  assert.equal(remove(cart, 'apple', 2), false);
  assert.deepEqual(lines(cart), [['apple', 1]]);
});

test('undo reverts the most recent change', () => {
  const cart = createCart();
  add(cart, 'apple', 2);
  add(cart, 'pear', 1);
  assert.equal(undo(cart), true);
  assert.deepEqual(lines(cart), [['apple', 2]]);
  remove(cart, 'apple', 1);
  assert.equal(undo(cart), true);
  assert.deepEqual(lines(cart), [['apple', 2]]);
});

test('undoing the removal of a last unit brings the line back', () => {
  const cart = createCart();
  add(cart, 'pear', 1);
  remove(cart, 'pear', 1);
  assert.equal(undo(cart), true);
  assert.equal(quantity(cart, 'pear'), 1);
});

test('undo with nothing left to undo answers false', () => {
  const cart = createCart();
  assert.equal(undo(cart), false);
});
