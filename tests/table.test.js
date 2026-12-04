import { test } from 'node:test';
import assert from 'node:assert/strict';
for (const title of ['alpha', 'beta']) {
  test(title, () => { assert.equal('a', 'b'); });
}
