import { readdirSync, rmSync } from 'node:fs';
import { join } from 'node:path';
import { toPattern } from './pattern.js';

export function matching(dir, glob) {
  const pattern = toPattern(glob);
  return readdirSync(dir, { withFileTypes: true })
    .filter((entry) => entry.isFile() && pattern.test(entry.name))
    .map((entry) => entry.name)
    .sort();
}

export function sweep(dir, glob, { dryRun = false } = {}) {
  const names = matching(dir, glob);
  if (!dryRun) for (const name of names) rmSync(join(dir, name));
  return names;
}
