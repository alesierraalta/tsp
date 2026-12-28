export function parseQuery(text) {
  const query = {};
  for (const [name, value] of new URLSearchParams(text)) {
    const path = name.split('.');
    const last = path.pop();
    let node = query;
    for (const key of path) {
      if (typeof node[key] !== 'object') node[key] = {};
      node = node[key];
    }
    node[last] = value;
  }
  return query;
}
