// inputs(name) reads one pack from this directory: one value per line, "" and "#" lines skipped, and a
// line starting with a quote decoded as a JSON string so control characters survive. Feed every value
// through the public entry points inside one bounded probe; never read a pack into the model's context.
import { readFileSync } from 'node:fs';
import { dirname, isAbsolute, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const here = dirname(fileURLToPath(import.meta.url));

export function inputs(name) {
  const file = isAbsolute(name) ? name : join(here, name.endsWith('.txt') ? name : `${name}.txt`);
  return readFileSync(file, 'utf8')
    .split('\n')
    .map((line) => (line.endsWith('\r') ? line.slice(0, -1) : line))
    .filter((line) => line !== '' && !line.startsWith('#'))
    .map((line) => (line.startsWith('"') ? decode(file, line) : line));
}

function decode(file, line) {
  try {
    return JSON.parse(line);
  } catch (err) {
    throw new Error(`${file}: ${line} is not a JSON string: ${err.message}`);
  }
}
