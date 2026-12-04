import { lineTotal } from './pricing.js';
import { tax } from './tax.js';
import { format } from './money.js';

// An invoice prints one line per item, then the net, the tax and the total.
export function invoice(items, rate) {
  const lines = items.map((item) => ({ ...item, total: lineTotal(item.qty, item.unitPrice) }));
  const net = lines.reduce((sum, l) => sum + l.total, 0);
  const t = tax(net, rate);
  return {
    lines: lines.map((l) => `${l.name} x${l.qty}: ${format(l.total)}`),
    net: format(net),
    tax: format(t),
    total: format(net + t),
  };
}
