import test from 'node:test';
import assert from 'node:assert/strict';
import { cacheKey, normalizeName } from '../src/keys.js';

const names = [
  '  Annual Report  ',
  'annual   report',
  'ANNUAL\tREPORT',
  'Cafe\u0301 Menu',
  'café menu',
  'Ünïcode  Name',
  'Ϊ́',
];

test('a name is normalised into the keyed form', () => {
  assert.equal(normalizeName('  Annual Report  '), 'annual report');
  assert.equal(normalizeName('ANNUAL\tREPORT'), 'annual report');
  assert.equal(normalizeName('Cafe\u0301 Menu'), 'café menu');
});

test('normalising a normalised name returns it unchanged', () => {
  for (const name of names) {
    assert.equal(normalizeName(normalizeName(name)), normalizeName(name), name);
  }
});

test('the key of a normalised name is the key of the name it came from', () => {
  for (const name of names) {
    assert.equal(cacheKey('docs', normalizeName(name)), cacheKey('docs', name), name);
  }
});
