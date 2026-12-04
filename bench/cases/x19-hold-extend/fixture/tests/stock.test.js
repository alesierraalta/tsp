import test from 'node:test';
import assert from 'node:assert/strict';
import { Stock } from '../src/stock.js';

const clock = () => {
  let t = 0;
  return { now: () => t, advance: (ms) => { t += ms; } };
};

test('a hold keeps its units aside until it is committed', () => {
  const c = clock();
  const stock = new Stock(10, { now: c.now });
  stock.reserve('a', 4);
  assert.equal(stock.available(), 6);
  assert.equal(stock.commit('a'), 4);
  assert.equal(stock.available(), 6);
});

test('extending a live hold keeps it for another full time-to-live', () => {
  const c = clock();
  const stock = new Stock(10, { ttlMs: 1000, now: c.now });
  stock.reserve('a', 3);
  c.advance(900);
  stock.extend('a');
  c.advance(900);
  assert.equal(stock.available(), 7);
});

test('extending an unknown hold throws', () => {
  const stock = new Stock(10);
  assert.throws(() => stock.extend('nope'), /unknown hold/);
});
