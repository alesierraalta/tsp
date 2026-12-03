import { parseAmount, formatCents } from './price.js';

// invoiceTotal prints the total of an invoice's lines, two decimals, in units.
export function invoiceTotal(lines) {
  return formatCents(lines.reduce((sum, line) => sum + parseAmount(line), 0));
}
