import { mkdir, mkdtemp, rename, rm, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { parseManifest } from './manifest.js';

export async function installTheme(themesDir, manifestText) {
  const manifest = parseManifest(manifestText);
  await mkdir(themesDir, { recursive: true });
  const staging = await mkdtemp(path.join(themesDir, '.staging-'));
  try {
    const assets = path.join(staging, 'assets');
    await mkdir(assets);
    for (const file of manifest.files) {
      const target = path.join(assets, file.path);
      const inside = path.relative(assets, target);
      if (inside === '' || inside === '..' || inside.startsWith(`..${path.sep}`)) {
        throw new Error(`file path ${file.path} is not allowed`);
      }
      await mkdir(path.dirname(target), { recursive: true });
      await writeFile(target, file.content);
    }
    const record = { id: manifest.id, extends: manifest.extends, tokens: manifest.tokens };
    await writeFile(path.join(staging, 'theme.json'), JSON.stringify(record, null, 2));
    const home = path.join(themesDir, manifest.id);
    await rm(home, { recursive: true, force: true });
    await rename(staging, home);
    return { id: manifest.id, files: manifest.files.length };
  } finally {
    await rm(staging, { recursive: true, force: true });
  }
}
