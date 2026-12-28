import { conflict, notFound } from '../util/errors.js';
import { clone } from '../util/json.js';
import { dayBucket, nowIso } from '../util/time.js';
import {
  createErasureRequest,
  matchesSubject,
  matchesWindow,
  requestSummary,
  sameRequestScope,
  transitionRequest,
} from './request.js';
import { previewRedaction, redactEvent } from './redact.js';

export class ErasureService {
  constructor(options = {}) {
    this.clock = options.clock ?? (() => new Date());
    this.store = options.store;
    this.partitions = options.partitions;
    this.dedupe = options.dedupe;
    this.suppressions = options.suppressions;
    this.audit = options.audit;
    this.queue = options.queue;
    this.defaultFields = options.defaultFields ?? [];
    this.requests = new Map();
  }

  selectStoreEvents(request) {
    if (!this.store) return [];
    return this.store.find('events', (row) => matchesSubject(row, request));
  }

  selectPartitionRows(tenant, request) {
    if (!this.partitions) return { days: [], byDay: new Map(), total: 0 };
    const fromDay = request.after ? dayBucket(request.after) : undefined;
    const toDay = request.before ? dayBucket(request.before) : undefined;
    const byDay = new Map();
    let total = 0;
    for (const day of this.partitions.days(tenant)) {
      if (fromDay !== undefined && day < fromDay) continue;
      if (toDay !== undefined && day > toDay) continue;
      const rows = this.partitions.partition(tenant, day);
      const indices = [];
      for (let index = 0; index < rows.length; index += 1) {
        if (rows[index]?.context?.user !== request.user || !matchesWindow(rows[index], request)) continue;
        indices.push(index);
      }
      if (indices.length > 0) {
        byDay.set(day, indices);
        total += indices.length;
      }
    }
    return { days: [...byDay.keys()], byDay, total };
  }

  countMatches(tenant, request) {
    const storeEvents = this.selectStoreEvents(request);
    const partitionRows = this.selectPartitionRows(tenant, request);
    const out = {
      events: storeEvents.length,
      partitions: partitionRows.total,
      days: partitionRows.days,
    };
    if (request.mode === 'redact') {
      out.redaction = previewRedaction(storeEvents, {
        fields: request.fields,
        pseudonymize: request.pseudonymize,
        clock: this.clock,
      });
    }
    return out;
  }

  plan(tenant, input = {}) {
    const request = createErasureRequest(tenant, input, {
      clock: this.clock,
      defaultFields: this.defaultFields,
    });
    return { dry_run: true, mode: request.mode, user: request.user, ...this.countMatches(tenant, request) };
  }

  submit(tenant, input = {}, options = {}) {
    const request = createErasureRequest(tenant, input, {
      clock: this.clock,
      actor: options.actor ?? 'admin',
      defaultFields: this.defaultFields,
    });
    if (input.dry_run === true || options.dry_run === true) {
      return { dry_run: true, request: clone(request), ...this.countMatches(tenant, request) };
    }
    for (const existing of this.requests.values()) {
      if (existing.status === 'pending' && sameRequestScope(existing, request)) {
        throw conflict('erasure_exists', `an open erasure request already covers ${request.user}`);
      }
    }
    this.requests.set(request.id, request);
    this.audit?.record('erasure.requested', {
      tenant,
      actor: request.actor,
      target: request.id,
      details: { user: request.user, mode: request.mode },
    });
    if (options.enqueue === true && this.queue) {
      this.queue.enqueue('erasure', { tenant, request_id: request.id }, { priority: options.priority ?? 1 });
    }
    return clone(request);
  }

  requireRequest(tenant, id) {
    const request = this.requests.get(String(id));
    if (!request || request.tenant !== String(tenant)) {
      throw notFound(`erasure request ${id}`);
    }
    return request;
  }

  get(tenant, id) {
    return clone(this.requireRequest(tenant, id));
  }

  list(tenant, options = {}) {
    return [...this.requests.values()]
      .filter((request) => tenant === undefined || request.tenant === String(tenant))
      .filter((request) => options.status === undefined || request.status === options.status)
      .filter((request) => options.user === undefined || request.user === String(options.user))
      .map((request) => clone(request));
  }

  cancel(tenant, id, options = {}) {
    const request = this.requireRequest(tenant, id);
    transitionRequest(request, 'cancelled', { clock: this.clock });
    this.audit?.record('erasure.cancelled', {
      tenant,
      actor: options.actor ?? request.actor,
      target: request.id,
      details: { user: request.user },
    });
    return clone(request);
  }

  applyDelete(tenant, request, storeEvents, partitionMatches) {
    const forgotten = new Set();
    let removedEvents = 0;
    if (this.store) {
      for (const row of storeEvents) {
        if (this.store.remove('events', row.id)) {
          removedEvents += 1;
          if (row.id !== undefined) forgotten.add(row.id);
        }
      }
    }
    let removedPartitions = 0;
    if (this.partitions) {
      for (const [day, indices] of partitionMatches.byDay.entries()) {
        const dropSet = new Set(indices);
        const rows = this.partitions.partition(tenant, day);
        for (const index of indices) {
          if (rows[index]?.id !== undefined) forgotten.add(rows[index].id);
        }
        const kept = rows.filter((_, index) => !dropSet.has(index));
        removedPartitions += indices.length;
        if (kept.length === 0) this.partitions.drop(tenant, day);
        else this.partitions.partitions.set(this.partitions.keyOf(tenant, day), kept);
      }
    }
    if (this.dedupe) {
      for (const eventId of forgotten) this.dedupe.forget(tenant, eventId);
    }
    return { events: removedEvents, partitions: removedPartitions };
  }

  applyRedact(tenant, request, storeEvents, partitionMatches) {
    const redactOptions = {
      fields: request.fields,
      pseudonymize: request.pseudonymize,
      clock: this.clock,
      tenant,
    };
    let redactedEvents = 0;
    if (this.store) {
      for (const row of storeEvents) {
        this.store.replace('events', row.id, redactEvent(row, redactOptions));
        redactedEvents += 1;
      }
    }
    let redactedPartitions = 0;
    if (this.partitions) {
      for (const [day, indices] of partitionMatches.byDay.entries()) {
        const rows = this.partitions.partition(tenant, day);
        const next = [...rows];
        for (const index of indices) {
          next[index] = redactEvent(rows[index], redactOptions);
          redactedPartitions += 1;
        }
        this.partitions.partitions.set(this.partitions.keyOf(tenant, day), next);
      }
    }
    return { events: redactedEvents, partitions: redactedPartitions };
  }

  run(tenant, id, options = {}) {
    const request = this.requireRequest(tenant, id);
    if (request.status !== 'pending') {
      throw conflict('erasure_not_pending', `erasure request ${id} is ${request.status}`);
    }
    const storeEvents = this.selectStoreEvents(request);
    const partitionMatches = this.selectPartitionRows(tenant, request);
    if (options.dry_run === true) {
      return {
        dry_run: true,
        request: clone(request),
        events: storeEvents.length,
        partitions: partitionMatches.total,
        days: partitionMatches.days,
      };
    }

    const applied =
      request.mode === 'delete'
        ? this.applyDelete(tenant, request, storeEvents, partitionMatches)
        : this.applyRedact(tenant, request, storeEvents, partitionMatches);

    let suppressed = false;
    if (request.suppress && this.suppressions) {
      this.suppressions.add(tenant, request.user, {
        reason: request.reason || 'erasure',
        request_id: request.id,
        ttl_days: request.ttl_days,
      });
      suppressed = true;
    }

    request.result = {
      mode: request.mode,
      events: applied.events,
      partitions: applied.partitions,
      days: partitionMatches.days,
      suppressed,
      at: nowIso(this.clock),
    };
    transitionRequest(request, 'completed', { clock: this.clock });
    this.audit?.record('erasure.completed', {
      tenant,
      actor: options.actor ?? request.actor,
      target: request.id,
      details: {
        user: request.user,
        mode: request.mode,
        events: applied.events,
        partitions: applied.partitions,
        suppressed,
      },
    });
    return clone(request);
  }

  runDue(tenant) {
    const pending = this.list(tenant, { status: 'pending' });
    const runs = pending.map((request) => this.run(request.tenant, request.id));
    return { runs, completed: runs.length };
  }

  stats(tenant) {
    return requestSummary(this.list(tenant));
  }
}
