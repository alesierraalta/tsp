// node testdata/triggers/main.mjs <variant directory>
import { resolve } from 'node:path';
import { pathToFileURL } from 'node:url';

const load = (file) => import(pathToFileURL(resolve(process.argv[2] ?? 'fixture', file)).href);
const { createEntry } = await load('src/entry.js');
const { renderEntry } = await load('src/render.js');

const entry = createEntry({ name: '<img src=x onerror=mark()>', message: 'hi' }, 0);
console.log(`D1 renderEntry(name '<img src=x onerror=mark()>') -> ${renderEntry(entry)}`);
