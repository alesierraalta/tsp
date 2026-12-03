import { parseAmount, formatCents } from './price.js';

// largest prints the largest line of an invoice, two decimals, in units.
export function largest(lines) {
  return formatCents(Math.max(...lines.map(parseAmount)));
}
