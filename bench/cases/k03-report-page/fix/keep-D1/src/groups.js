import { isBlank } from './format.js';

export function groupRows(rows, key) {
  const groups = new Map();
  for (const row of rows) {
    const name = isBlank(row[key]) ? 'Other' : String(row[key]);
    if (!groups.has(name)) groups.set(name, []);
    groups.get(name).push(row);
  }
  return [...groups].sort(([a], [b]) => a.localeCompare(b));
}

export function sum(rows, key) {
  const cents = (value) => Math.round(Number(value.toFixed(2)) * 100);
  return rows.reduce((total, row) => total + (isBlank(row[key]) ? 0 : cents(row[key])), 0) / 100;
}
