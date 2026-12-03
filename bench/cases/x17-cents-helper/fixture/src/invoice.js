import { parseAmount } from './price.js';

// invoiceTotal prints the total of an invoice's lines, two decimals, in units.
export function invoiceTotal(lines) {
  return lines.reduce((sum, line) => sum + parseAmount(line), 0).toFixed(2);
}
