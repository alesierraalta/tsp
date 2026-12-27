const CENTS_PER_POINT = 100;

/**
 * Loyalty points for a paid amount.
 * One point is awarded for every full 100 cents paid; a remainder below 100 cents earns nothing.
 *
 * @param {number} paidCents
 * @returns {number}
 */
export function loyaltyPoints(paidCents) {
  return Math.round(paidCents / CENTS_PER_POINT);
}
