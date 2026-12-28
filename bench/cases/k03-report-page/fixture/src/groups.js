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
  return rows.reduce((total, row) => total + (isBlank(row[key]) ? 0 : row[key]), 0);
}
