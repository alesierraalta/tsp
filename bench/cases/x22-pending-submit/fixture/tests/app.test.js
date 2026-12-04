import test from 'node:test';
import assert from 'node:assert/strict';
import { validateName } from '../src/app.js';

test('validateName trims and accepts valid names', () => {
  assert.equal(validateName('  Ada  '), 'Ada');
});

test('validateName rejects short names', () => {
  assert.throws(() => validateName('A'));
});
