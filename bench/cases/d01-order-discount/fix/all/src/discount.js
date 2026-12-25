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
  const shares = lineCents.map((cents) => Math.floor((discountCents * cents) / total));
  let left = discountCents - shares.reduce((sum, share) => sum + share, 0);
  for (let i = 0; left > 0; i += 1) {
    if (lineCents[i] === 0) continue;
    shares[i] += 1;
    left -= 1;
  }
  return shares;
}
