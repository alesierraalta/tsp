const wildcards = { '*': '.*', '?': '.' };

export function toPattern(glob) {
  if (!glob) throw new RangeError('a glob is required');
  const source = Array.from(glob, (char) => wildcards[char] ?? char.replace(/[.*+?^${}()|[\]\\]/, '\\$&')).join('');
  return new RegExp(`^${source}$`, 'su');
}
