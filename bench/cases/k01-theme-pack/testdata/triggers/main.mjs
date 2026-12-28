import { existsSync } from 'node:fs';
import { mkdtemp, rm } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { pathToFileURL } from 'node:url';

const [project, which] = process.argv.slice(2);
const load = (name) => import(pathToFileURL(path.resolve(project, 'src', name)).href);
const { installTheme } = await load('install.js');
const { resolveTheme } = await load('resolve.js');
const box = await mkdtemp(path.join(os.tmpdir(), 'probe-'));
const themes = path.join(box, 'themes');
try {
  if (which === 'D1') {
    let result = 'installed';
    try {
      await installTheme(themes, JSON.stringify({ id: 'a', files: [{ path: '../../../outside.txt', content: 'x' }] }));
    } catch {
      result = 'rejected';
    }
    console.log(`D1 install file "../../../outside.txt" -> ${result}, written outside themes: ${existsSync(path.join(box, 'outside.txt'))}`);
  }
  if (which === 'D2') {
    await installTheme(themes, JSON.stringify({ id: 'base', tokens: { accent: 'blue', link: '{accent}' } }));
    await installTheme(themes, JSON.stringify({ id: 'red', extends: 'base', tokens: { accent: 'red' } }));
    console.log(`D2 resolve red (base link={accent}, red accent=red) -> ${JSON.stringify(await resolveTheme(themes, 'red'))}`);
  }
} finally {
  await rm(box, { recursive: true, force: true });
}
