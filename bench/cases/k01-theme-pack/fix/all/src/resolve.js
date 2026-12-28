import { readFile } from 'node:fs/promises';
import path from 'node:path';

const REFERENCE = /^\{([^{}]+)\}$/;

async function load(themesDir, id) {
  try {
    return JSON.parse(await readFile(path.join(themesDir, id, 'theme.json'), 'utf8'));
  } catch (error) {
    if (error.code === 'ENOENT') throw new Error(`theme ${id} is not installed`);
    throw error;
  }
}

function expand(tokens) {
  const lookup = (name, visiting) => {
    if (!Object.hasOwn(tokens, name)) throw new Error(`unknown token ${name}`);
    const match = REFERENCE.exec(String(tokens[name]));
    if (!match) return tokens[name];
    if (visiting.has(name)) throw new Error(`token loop at ${name}`);
    return lookup(match[1], new Set(visiting).add(name));
  };
  return Object.fromEntries(Object.keys(tokens).map((name) => [name, lookup(name, new Set())]));
}

async function merged(themesDir, id, seen) {
  if (seen.has(id)) throw new Error(`theme ${id} extends itself`);
  seen.add(id);
  const theme = await load(themesDir, id);
  const inherited = theme.extends ? await merged(themesDir, theme.extends, seen) : {};
  return { ...inherited, ...theme.tokens };
}

export async function resolveTheme(themesDir, id) {
  return expand(await merged(themesDir, id, new Set()));
}
