// node testdata/triggers/main.mjs <variant directory>
import { resolve } from 'node:path';
import { pathToFileURL } from 'node:url';

const { parseQuery } = await import(pathToFileURL(resolve(process.argv[2] ?? 'fixture', 'src/query.js')).href);
parseQuery('__proto__.marked=yes');
console.log(`D1 parseQuery('__proto__.marked=yes'); ({}).marked -> ${({}).marked}`);
