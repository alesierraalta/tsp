import test from 'node:test';
import assert from 'node:assert/strict';
import { quoteBooking } from '../src/booking.js';

test('quotes a three night stay', () => {
  const quote = quoteBooking({ guest: 'Ana', room: 'double', nights: 3 });
  assert.equal(quote.totalCents, 27000);
  assert.equal(quote.label, '270.00');
});

test('refuses an unknown room', () => {
  assert.throws(() => quoteBooking({ guest: 'Ana', room: 'attic', nights: 1 }), TypeError);
});
