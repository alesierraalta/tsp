import test from 'node:test';
import assert from 'node:assert/strict';
import { Outbox } from '../src/outbox.js';

test('holds messages during a lunch break and flushes them afterwards', () => {
  const outbox = new Outbox({ from: '12:00', to: '13:00' });
  assert.equal(outbox.deliver('a', '11:59'), 'sent');
  assert.equal(outbox.deliver('b', '12:00'), 'held');
  assert.equal(outbox.flush('12:30'), 0);
  assert.equal(outbox.flush('13:00'), 1);
  assert.deepEqual(outbox.sent, ['a', 'b']);
});

test('rejects a malformed time', () => {
  const outbox = new Outbox({ from: '12:00', to: '13:00' });
  assert.throws(() => outbox.deliver('a', '7pm'), TypeError);
});
