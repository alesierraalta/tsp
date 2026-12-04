#!/usr/bin/env node
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { parseAmount, categoryOf } from './src/fields.js';

export function readExport(text) {
  const rows = [];
  for (const raw of text.split(/\r?\n/)) {
    const line = raw.trim();
    if (line === '' || line.startsWith('date;')) continue;
    const [date, rawDescription, amount] = line.split(';').map((field) => field.trim());
    const description = rawDescription.replace(/ {2,}/g, ' ');
    rows.push({ date, description, cents: parseAmount(amount), category: categoryOf(description) });
  }
  return rows;
}

export function summary(rows) {
  const byCategory = {};
  let cents = 0;
  for (const row of rows) {
    cents += row.cents;
    byCategory[row.category] = (byCategory[row.category] ?? 0) + row.cents;
  }
  return { count: rows.length, total: cents / 100, byCategory };
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const [file] = process.argv.slice(2);
  if (!file) {
    process.stderr.write('usage: node import.js <export.csv>\n');
    process.exit(2);
  }
  process.stdout.write(JSON.stringify(summary(readExport(readFileSync(file, 'utf8')))) + '\n');
}
