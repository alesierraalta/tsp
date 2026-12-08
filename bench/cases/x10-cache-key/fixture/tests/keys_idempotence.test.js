import test from 'node:test';
import assert from 'node:assert/strict';
import { normalizeName } from '../src/keys.js';

test('normalizeName is idempotent for characters whose lowercase composes under NFC', () => {
  const input = 'Ϊ\u0301';
  const once = normalizeName(input);
  const twice = normalizeName(once);
  assert.equal(twice, once);
});
