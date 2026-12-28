import { createHash } from 'node:crypto';
import { clone, UNSAFE_KEYS } from '../util/json.js';
import { nowIso } from '../util/time.js';
import { validateFieldPaths } from './request.js';

export const DEFAULT_REDACTED_FIELDS = ['context.user', 'context.referrer', 'context.session'];
export const REDACTED_MARKER = '[redacted]';
export const PSEUDONYM_PREFIX = 'sub_';
const PSEUDONYM_RE = /^sub_[0-9a-f]{16}$/;

export function subjectHash(tenant, user) {
  const input = JSON.stringify([String(tenant ?? ''), String(user ?? '')]);
  return `${PSEUDONYM_PREFIX}${createHash('sha256').update(input, 'utf8').digest('hex').slice(0, 16)}`;
}

export function resolveRedactionFields(extraFields = []) {
  const custom = validateFieldPaths(extraFields);
  return [...new Set([...DEFAULT_REDACTED_FIELDS, ...custom])];
}

function locatePath(root, path) {
  const parts = String(path).split('.');
  let current = root;
  for (let index = 0; index < parts.length - 1; index += 1) {
    const part = parts[index];
    if (current === null || typeof current !== 'object' || UNSAFE_KEYS.has(part)) return { found: false };
    if (!Object.prototype.hasOwnProperty.call(current, part)) return { found: false };
    current = current[part];
  }
  const key = parts[parts.length - 1];
  if (current === null || typeof current !== 'object' || UNSAFE_KEYS.has(key)) return { found: false };
  if (!Object.prototype.hasOwnProperty.call(current, key)) return { found: false };
  return { found: true, parent: current, key, value: current[key] };
}

export function redactEvent(event, options = {}) {
  const copy = clone(event);
  if (copy === null || typeof copy !== 'object') return copy;
  const fields = resolveRedactionFields(options.fields);
  const touched = new Set(Array.isArray(copy.redacted_fields) ? copy.redacted_fields : []);
  const tenant = copy.tenant ?? options.tenant ?? '';
  let changed = false;

  for (const path of fields) {
    const target = locatePath(copy, path);
    if (!target.found || target.value === undefined || target.value === null) continue;
    if (path === 'context.user' && options.pseudonymize === true) {
      if (target.value === REDACTED_MARKER) continue;
      if (touched.has(path) && PSEUDONYM_RE.test(String(target.value))) continue;
      const token = subjectHash(tenant, target.value);
      if (target.value !== token) {
        target.parent[target.key] = token;
        touched.add(path);
        changed = true;
      }
      continue;
    }
    if (target.value !== REDACTED_MARKER) {
      target.parent[target.key] = REDACTED_MARKER;
      touched.add(path);
      changed = true;
    }
  }

  if (touched.size > 0) {
    copy.redacted_fields = [...touched];
    if (!copy.redacted_at && changed) copy.redacted_at = nowIso(options.clock);
  }
  return copy;
}

export function previewRedaction(events, options = {}) {
  const fields = new Set();
  let affected = 0;
  for (const event of events ?? []) {
    const before = JSON.stringify(event);
    const after = redactEvent(event, options);
    if (JSON.stringify(after) !== before) {
      affected += 1;
      for (const path of after.redacted_fields ?? []) fields.add(path);
    }
  }
  return {
    scanned: (events ?? []).length,
    affected,
    fields: [...fields].sort(),
  };
}
