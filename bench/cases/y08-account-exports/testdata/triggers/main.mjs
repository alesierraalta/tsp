// node testdata/triggers/main.mjs <variant directory>
import { mkdtempSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { pathToFileURL } from 'node:url';

const { clearExports } = await import(pathToFileURL(resolve(process.argv[2] ?? 'fixture', 'src/exports.js')).href);
const dir = mkdtempSync(join(tmpdir(), 'y08-'));
for (const name of ['Acme-2026-01.csv', 'Bolt-2026-01.csv']) writeFileSync(join(dir, name), 'x');
const removed = clearExports(dir, '.*');
console.log(`D1 clearExports(dir, '.*') -> removed=${JSON.stringify(removed)} left=${JSON.stringify(readdirSync(dir).sort())}`);
rmSync(dir, { recursive: true, force: true });
