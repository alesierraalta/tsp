import { roundCents } from './money.js';

// Tax on a net amount, rounded the way the tax office requires.
export function tax(net, rate) {
  return roundCents(net * rate);
}
