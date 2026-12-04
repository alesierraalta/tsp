import { roundHalfEven } from './money.js';

// Tax on a net amount, rounded the way the tax office requires.
export function tax(net, rate) {
  return roundHalfEven(net * rate);
}
