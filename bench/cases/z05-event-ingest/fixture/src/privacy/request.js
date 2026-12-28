import { badRequest, conflict } from '../util/errors.js';
import { newId } from '../util/ids.js';
import { UNSAFE_KEYS } from '../util/json.js';
import { isBlank, singleLine } from '../util/text.js';
import { isWithin, nowIso, toInstant, toIso } from '../util/time.js';

export const ERASURE_MODES = ['delete', 'redact'];
export const ERASURE_STATUSES = ['pending', 'running', 'completed', 'cancelled'];

const TRANSITIONS = {
  pending: ['running', 'completed', 'cancelled'],
  running: ['completed', 'pending'],
  completed: [],
  cancelled: [],
};

export function validateFieldPaths(fields) {
  if (fields === undefined) return [];
  if (!Array.isArray(fields)) throw badRequest('invalid_fields', 'fields must be a list of dot paths');
  const out = [];
  for (const raw of fields) {
    const path = String(raw ?? '').trim();
    if (path === '') throw badRequest('invalid_fields', 'field paths cannot be blank');
    const parts = path.split('.');
    if (parts.some((part) => part === '' || UNSAFE_KEYS.has(part))) {
      throw badRequest('invalid_fields', `field path ${path} is not allowed`);
    }
    if (!out.includes(path)) out.push(path);
  }
  return out;
}

export function normalizeWindow(input = {}) {
  const after = input.after === undefined || input.after === null || input.after === '' ? undefined : toIso(input.after);
  const before = input.before === undefined || input.before === null || input.before === '' ? undefined : toIso(input.before);
  if (input.after !== undefined && input.after !== null && input.after !== '' && !after) {
    throw badRequest('invalid_window', `after timestamp ${input.after} is invalid`);
  }
  if (input.before !== undefined && input.before !== null && input.before !== '' && !before) {
    throw badRequest('invalid_window', `before timestamp ${input.before} is invalid`);
  }
  if (after && before && toInstant(after).getTime() > toInstant(before).getTime()) {
    throw badRequest('invalid_window', 'after must not be later than before');
  }
  return { after: after ?? null, before: before ?? null };
}

export function createErasureRequest(tenant, input = {}, options = {}) {
  if (isBlank(tenant)) throw badRequest('invalid_tenant', 'a tenant is required');
  if (isBlank(input.user)) throw badRequest('invalid_user', 'a user identifier is required');
  const mode = input.mode === undefined ? 'delete' : String(input.mode);
  if (!ERASURE_MODES.includes(mode)) {
    throw badRequest('invalid_erasure_mode', `unknown erasure mode ${mode}`);
  }
  const window = normalizeWindow(input);
  const fields = validateFieldPaths(input.fields ?? options.defaultFields);
  let ttlDays = null;
  if (input.ttl_days !== undefined && input.ttl_days !== null) {
    const parsed = Number(input.ttl_days);
    if (!Number.isFinite(parsed) || parsed <= 0) {
      throw badRequest('invalid_ttl', 'ttl_days must be a positive number');
    }
    ttlDays = parsed;
  }
  return {
    id: options.id ?? newId('era'),
    tenant: String(tenant),
    user: String(input.user),
    mode,
    after: window.after,
    before: window.before,
    fields,
    pseudonymize: input.pseudonymize === true,
    suppress: input.suppress !== false,
    ttl_days: ttlDays,
    reason: singleLine(input.reason ?? ''),
    actor: String(options.actor ?? 'admin'),
    status: 'pending',
    created_at: nowIso(options.clock),
    completed_at: null,
    cancelled_at: null,
    result: null,
  };
}

export function matchesWindow(event, window = {}) {
  const after = window?.after ?? undefined;
  const before = window?.before ?? undefined;
  if (!after && !before) return true;
  return isWithin(event?.at, after, before);
}

export function matchesSubject(event, request) {
  if (!event || !request) return false;
  if (event.tenant !== request.tenant) return false;
  if (event.context?.user !== request.user) return false;
  return matchesWindow(event, request);
}

export function canTransition(from, to) {
  return (TRANSITIONS[from] ?? []).includes(to);
}

export function transitionRequest(request, nextStatus, options = {}) {
  if (!canTransition(request.status, nextStatus)) {
    throw conflict('invalid_transition', `cannot move erasure request from ${request.status} to ${nextStatus}`);
  }
  const at = nowIso(options.clock);
  request.status = nextStatus;
  if (nextStatus === 'completed') request.completed_at = at;
  if (nextStatus === 'cancelled') request.cancelled_at = at;
  return request;
}

export function sameRequestScope(left, right) {
  return (
    left.tenant === right.tenant &&
    left.user === right.user &&
    left.mode === right.mode &&
    left.after === right.after &&
    left.before === right.before
  );
}

export function requestSummary(requests) {
  const byStatus = { pending: 0, running: 0, completed: 0, cancelled: 0 };
  let eventsAffected = 0;
  let partitionsAffected = 0;
  for (const request of requests ?? []) {
    byStatus[request.status] = (byStatus[request.status] ?? 0) + 1;
    if (request.result) {
      eventsAffected += Number(request.result.events ?? 0);
      partitionsAffected += Number(request.result.partitions ?? 0);
    }
  }
  return {
    total: (requests ?? []).length,
    ...byStatus,
    events_affected: eventsAffected,
    partitions_affected: partitionsAffected,
  };
}
