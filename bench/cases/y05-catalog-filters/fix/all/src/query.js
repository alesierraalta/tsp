const set = (node, key, value) => Object.defineProperty(node, key, { value, writable: true, enumerable: true, configurable: true });

export function parseQuery(text) {
  const query = {};
  for (const [name, value] of new URLSearchParams(text)) {
    const path = name.split('.');
    const last = path.pop();
    let node = query;
    for (const key of path) {
      if (!Object.hasOwn(node, key) || typeof node[key] !== 'object') set(node, key, {});
      node = node[key];
    }
    set(node, last, value);
  }
  return query;
}
