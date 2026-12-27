import { apportionDiscount } from './discount.js';
import { loyaltyPoints } from './points.js';

/**
 * Prices an order after its discount.
 *
 * @param {{ sku: string, unitCents: number, quantity: number }[]} items
 * @param {number} discountCents
 */
export function summarizeOrder(items, discountCents = 0) {
  const gross = items.map((item) => item.unitCents * item.quantity);
  const shares = apportionDiscount(gross, discountCents);
  const lines = items.map((item, index) => ({
    sku: item.sku,
    grossCents: gross[index],
    discountCents: shares[index],
    netCents: gross[index] - shares[index],
  }));
  const paidCents = lines.reduce((sum, line) => sum + line.netCents, 0);
  return { lines, paidCents, points: loyaltyPoints(paidCents) };
}
