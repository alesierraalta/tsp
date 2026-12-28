import { readdirSync, rmSync } from 'node:fs';
import { join } from 'node:path';

export function listExports(dir, customer) {
  if (!customer) throw new RangeError('a customer name is required');
  const literal = customer.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  const pattern = new RegExp(`^${literal}-\\d{4}-\\d{2}\\.csv$`);
  return readdirSync(dir, { withFileTypes: true })
    .filter((entry) => entry.isFile() && pattern.test(entry.name))
    .map((entry) => entry.name)
    .sort();
}

export function clearExports(dir, customer) {
  const names = listExports(dir, customer);
  for (const name of names) rmSync(join(dir, name));
  return names;
}
