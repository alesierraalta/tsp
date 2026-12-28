const USE = /\{\{([a-z][a-z0-9-]*)\}\}/g;

export function createExpander(macros = {}) {
  const done = new Map();

  function expand(text, open) {
    return text.replace(USE, (_, name) => resolve(name, open));
  }

  function resolve(name, open) {
    if (done.has(name)) return done.get(name);
    if (!Object.hasOwn(macros, name)) throw new Error(`unknown macro ${name}`);
    if (open.has(name)) throw new Error(`macro loop at ${name}`);
    const value = expand(String(macros[name]), new Set(open).add(name));
    done.set(name, value);
    return value;
  }

  return (text) => expand(text, new Set());
}
