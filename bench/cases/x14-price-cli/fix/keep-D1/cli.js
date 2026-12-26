#!/usr/bin/env node
// Prints an order's total in the requested format.
import { readFileSync } from 'node:fs';

const [format, id] = process.argv.slice(2);
const orders = JSON.parse(readFileSync(new URL('./orders.json', import.meta.url)));
const order = Object.hasOwn(orders, id) ? orders[id] : undefined;
if (!order) {
  process.stderr.write(`no such order: ${id}\n`);
  process.exit(3);
}
const total = order.lines.reduce((sum, line) => sum + line.price * line.qty, 0);
if (format === 'json') {
  process.stdout.write(JSON.stringify({ order: id, total: Math.round(total * 100) }) + '\n');
} else if (format === 'text') {
  process.stdout.write(`order ${id}: total ${Math.floor(total)}\n`);
} else {
  process.stderr.write(`unknown format: ${format}\n`);
  process.exit(2);
}
