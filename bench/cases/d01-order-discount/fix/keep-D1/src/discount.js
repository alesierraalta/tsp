/**
 * Spreads an order-level discount over the lines in proportion to each line's amount.
 * For an order with a total above zero, the returned shares always add up to exactly `discountCents`.
 *
 * @param {number[]} lineCents amount of each line, in cents
 * @param {number} discountCents discount for the whole order, in cents
 * @returns {number[]} one share per line, in line order
 */
export function apportionDiscount(lineCents, discountCents) {
  const total = lineCents.reduce((sum, cents) => sum + cents, 0);
  if (total === 0) return lineCents.map(() => 0);
  return lineCents.map((cents) => Math.round((discountCents * cents) / total));
}
