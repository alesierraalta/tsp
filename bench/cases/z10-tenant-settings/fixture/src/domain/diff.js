import { BLOCKED_KEYS } from './settings.js';

const isObj = (v) => v !== null && typeof v === 'object' && !Array.isArray(v);

/** Deep-clones a JSON-compatible settings value. */
export const cloneValue = (value) => structuredClone(value);

function diffObject(before, after) {
  const patch = {};
  for (const key of Object.keys(after)) {
    if (BLOCKED_KEYS.has(key)) continue;
    const nextValue = after[key];
    const hasPrev = Object.hasOwn(before, key);
    const prevValue = hasPrev ? before[key] : undefined;
    if (isObj(nextValue) && isObj(prevValue)) {
      const nested = diffObject(prevValue, nextValue);
      if (Object.keys(nested).length > 0) patch[key] = nested;
    } else if (!hasPrev || !Object.is(prevValue, nextValue)) {
      patch[key] = isObj(nextValue) || Array.isArray(nextValue) ? cloneValue(nextValue) : nextValue;
    }
  }
  return patch;
}

/** Returns the minimal nested patch of values in `after` that differ from `before`. */
export function diffSettings(before, after) {
  if (!isObj(before) || !isObj(after)) throw new TypeError('diffSettings expects plain objects');
  return diffObject(before, after);
}

/** Returns true when a diff object contains no changed leaf values. */
export function isEmptyDiff(diff) {
  if (!isObj(diff)) return true;
  return Object.values(diff).every((value) => isObj(value) && isEmptyDiff(value));
}

function collectPaths(diff, prefix, out) {
  for (const key of Object.keys(diff)) {
    if (BLOCKED_KEYS.has(key)) continue;
    const path = prefix ? `${prefix}.${key}` : key;
    if (isObj(diff[key])) collectPaths(diff[key], path, out);
    else out.push(path);
  }
}

/** Lists sorted dot-separated paths whose values differ between `before` and `after`. */
export function changedPaths(before, after) {
  const paths = [];
  collectPaths(diffSettings(before, after), '', paths);
  return paths.sort();
}
