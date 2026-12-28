import { loadDataset } from '../etl/loader.js';
import { Dataset } from '../etl/store.js';
import { assertBalanced, shareTable } from '../money/allocate.js';
import { subtractCents } from '../money/decimal.js';
import { ImportError, notFound } from '../util/errors.js';
import { datasetDigest, diffDatasets } from './diff.js';

function applyPatchRow(entry) {
  const next = { ...entry.after };
  for (const change of entry.changes) {
    if (!(change.column in next)) next[change.column] = change.after ?? null;
  }
  return next;
}

/**
 * Tracks staged CSV import batches, applies them with optimistic concurrency
 * checks, reconciles their net money delta, and supports rollback to the exact
 * pre-batch dataset state.
 */
export class BatchJournal {
  constructor(options = {}) {
    this.now = options.now;
    this.limit = options.limit;
    this.entries = new Map();
    this.snapshots = new Map();
    this.schemas = new Map();
    this.order = [];
    this.sequence = 0;
  }

  _timestamp() {
    const raw = typeof this.now === 'function' ? this.now() : (this.now ?? Date.now());
    return new Date(raw).toISOString();
  }

  _nextId() {
    this.sequence += 1;
    return `batch_${String(this.sequence).padStart(4, '0')}`;
  }

  _require(batchId) {
    const record = this.entries.get(batchId);
    if (!record) throw notFound(`batch ${batchId}`);
    return record;
  }

  _public(record) {
    return { ...record };
  }

  /**
   * Validates incoming CSV text, computes its diff against currentDataset, and
   * stores a pending batch along with a snapshot for later rollback.
   */
  stage(name, currentDataset, csvText, options = {}) {
    const id = options.id ?? this._nextId();
    if (this.entries.has(id)) throw new ImportError('duplicate_batch', `batch ${id} already exists`);
    const loaded = loadDataset(name, csvText, {
      limit: options.limit ?? this.limit,
      allowUnknown: options.allowUnknown,
      delimiter: options.delimiter,
    });
    const diff = diffDatasets(currentDataset, loaded.dataset);
    const snapshot = currentDataset ? currentDataset.all().map((row) => ({ ...row })) : [];
    const record = {
      id,
      dataset: name,
      status: 'pending',
      note: String(options.note ?? ''),
      sourceUrl: String(options.sourceUrl ?? ''),
      author: String(options.author ?? ''),
      createdAt: this._timestamp(),
      appliedAt: null,
      rejectedAt: null,
      rolledBackAt: null,
      rejectionReason: '',
      existed: Boolean(currentDataset),
      baseChecksum: datasetDigest(currentDataset),
      appliedChecksum: null,
      diff,
    };
    this.entries.set(id, record);
    this.snapshots.set(id, snapshot);
    this.schemas.set(id, loaded.dataset.schema);
    this.order.push(id);
    return this._public(record);
  }

  /**
   * Applies a pending batch to currentDataset. Refuses stale batches whose
   * dataset digest changed since staging unless options.force is true.
   */
  apply(batchId, currentDataset, options = {}) {
    const record = this._require(batchId);
    if (record.status !== 'pending') {
      throw new ImportError('invalid_batch_state', `batch ${batchId} is ${record.status}, expected pending`);
    }
    if (!options.force && datasetDigest(currentDataset) !== record.baseChecksum) {
      throw new ImportError('stale_batch', `dataset ${record.dataset} changed after batch ${batchId} was staged`);
    }
    const target = currentDataset ?? new Dataset(this.schemas.get(batchId));
    if (options.force) {
      const removing = new Set(record.diff.removed.map((entry) => entry.key));
      for (const entry of record.diff.added) {
        if (!removing.has(entry.key) && target.get(entry.key) !== undefined) {
          throw new ImportError('batch_conflict', `cannot apply batch ${batchId}: key ${entry.key} already exists`);
        }
      }
    }
    for (const entry of record.diff.removed) target.remove(entry.key);
    for (const entry of record.diff.updated) target.upsert(applyPatchRow(entry));
    for (const entry of record.diff.added) target.add({ ...entry.after });
    record.status = 'applied';
    record.appliedAt = this._timestamp();
    record.appliedChecksum = datasetDigest(target);
    return { batch: this._public(record), dataset: target, created: !currentDataset };
  }

  reject(batchId, reason = '') {
    const record = this._require(batchId);
    if (record.status !== 'pending') {
      throw new ImportError('invalid_batch_state', `batch ${batchId} is ${record.status}, expected pending`);
    }
    record.status = 'rejected';
    record.rejectedAt = this._timestamp();
    record.rejectionReason = String(reason ?? '');
    return this._public(record);
  }

  /**
   * Restores the dataset to the exact rows and money totals it held before the
   * most recently applied batch for that dataset was staged.
   */
  rollback(batchId, currentDataset) {
    const record = this._require(batchId);
    if (record.status !== 'applied') {
      throw new ImportError('invalid_batch_state', `batch ${batchId} is ${record.status}, expected applied`);
    }
    const latest = this.latestApplied(record.dataset);
    if (!latest || latest.id !== batchId) {
      throw new ImportError(
        'rollback_order',
        `batch ${batchId} cannot be rolled back before newer batch ${latest?.id ?? 'unknown'}`,
      );
    }
    const snapshot = this.snapshots.get(batchId) ?? [];
    if (record.existed && currentDataset) currentDataset.replaceAll(snapshot);
    record.status = 'rolled_back';
    record.rolledBackAt = this._timestamp();
    return { batch: this._public(record), existed: record.existed, dataset: record.existed ? currentDataset : undefined };
  }

  /**
   * Checks a batch's net money delta against expectedTotalCents and optionally
   * allocates that delta across cost-center weights.
   */
  reconcile(batchId, expectedTotalCents, options = {}) {
    const record = this._require(batchId);
    if (!Number.isInteger(expectedTotalCents)) {
      throw new TypeError(`expected total must be whole cents: ${expectedTotalCents}`);
    }
    const moneyColumn = options.money ?? record.diff.moneyColumns[0];
    const actualDeltaCents = moneyColumn ? (record.diff.moneyDeltaCents[moneyColumn] ?? 0) : 0;
    const varianceCents = subtractCents(actualDeltaCents, expectedTotalCents);
    let allocations;
    if (Array.isArray(options.weights) && options.weights.length > 0) {
      allocations = shareTable(actualDeltaCents, options.weights, options.labels);
      assertBalanced(allocations, 'amount', actualDeltaCents);
    }
    return {
      batchId: record.id,
      dataset: record.dataset,
      moneyColumn,
      expectedDeltaCents: expectedTotalCents,
      actualDeltaCents,
      varianceCents,
      balanced: varianceCents === 0,
      allocations,
    };
  }

  get(batchId) {
    return this._public(this._require(batchId));
  }

  list(filter = {}) {
    return this.order
      .map((id) => this.entries.get(id))
      .filter((r) => (!filter.dataset || r.dataset === filter.dataset) && (!filter.status || r.status === filter.status))
      .map((r) => this._public(r));
  }

  latestApplied(datasetName) {
    for (let i = this.order.length - 1; i >= 0; i -= 1) {
      const r = this.entries.get(this.order[i]);
      if (r.dataset === datasetName && r.status === 'applied') return this._public(r);
    }
    return undefined;
  }
}
