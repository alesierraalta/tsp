import { Stock } from './stock.js';

// A one-line view of a stock for the shop's dashboard.
export function line(name, stock) {
  const held = stock.holds();
  return `${name}: ${stock.available()} available, ${held.length} held`;
}

export function restockNeeded(stock, threshold) {
  return stock.available() < threshold;
}

export function fresh(onHand, options) {
  return new Stock(onHand, options);
}
