import { exec } from 'node:child_process';

export function compileHooks(hooks) {
  if (!Array.isArray(hooks)) throw new TypeError('hooks must be a list');
  return hooks.map(({ branches, command, cwd = process.cwd() }) => {
    if (typeof branches !== 'string' || branches === '') {
      throw new TypeError('a hook needs a branch pattern');
    }
    if (typeof command !== 'string' || command === '') {
      throw new TypeError('a hook needs a command');
    }
    const literal = (part) => part.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
    const pattern = new RegExp(`^${branches.split('*').map(literal).join('[^/]*')}$`);
    return { pattern, command, cwd };
  });
}

export function runHook({ command, cwd }, branch) {
  const word = `'${branch.replaceAll("'", () => "'\\''")}'`;
  const line = command.replaceAll('{branch}', () => word);
  return new Promise((resolve) => {
    exec(line, { cwd }, (error, stdout, stderr) => {
      resolve({ ok: !error, stdout, stderr });
    });
  });
}
