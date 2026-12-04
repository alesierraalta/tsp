import { roundCents } from './money.js';

export function lineTotal(qty, unitPrice) {
  return roundCents(qty * unitPrice);
}

export function discount(amount, percent) {
  return roundCents(amount * (1 - percent / 100));
}
