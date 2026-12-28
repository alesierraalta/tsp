import { badRequest, conflict, forbidden, notFound } from '../util/errors.js';
import { newId } from '../util/ids.js';
import { singleLine } from '../util/text.js';
import { diffMilliseconds, diffMinutes, nowIso, toInstant } from '../util/time.js';
import { ENVIRONMENTS } from './environments.js';
import { isBlocking } from './incidents.js';

export const TRAIN_STATES = ['open', 'locked', 'baking', 'shipping', 'shipped', 'aborted'];
export const TERMINAL_TRAIN_STATES = ['shipped', 'aborted'];
export const TRAIN_TRANSITIONS = {
  open: ['locked', 'aborted'],
  locked: ['baking', 'aborted'],
  baking: ['shipping', 'aborted'],
  shipping: ['shipped', 'aborted'],
  shipped: [],
  aborted: [],
};

const NEXT_STATE = { open: 'locked', locked: 'baking', baking: 'shipping', shipping: 'shipped' };
const PROGRESS_BY_STATE = { open: 20, locked: 40, baking: 60, shipping: 80, shipped: 100, aborted: 0 };

export function isTerminalTrain(status) {
  return TERMINAL_TRAIN_STATES.includes(String(status));
}

export function canTransitionTrain(from, to) {
  return (TRAIN_TRANSITIONS[from] ?? []).includes(to);
}

export function nextTrainState(status) {
  return NEXT_STATE[String(status)];
}

export function trainProgress(train) {
  return PROGRESS_BY_STATE[train?.status] ?? 0;
}

export function trainWindow(train) {
  return { cut_at: train.cut_at, ship_at: train.ship_at, bake_minutes: train.bake_minutes, minutes: diffMinutes(train.cut_at, train.ship_at) };
}

export function normalizeTrain(input = {}, options = {}) {
  const name = singleLine(input.name ?? '');
  if (name === '') throw badRequest('invalid_train', 'a train needs a name');
  const rawEnv = input.environment === undefined ? 'development' : String(input.environment).toLowerCase();
  if (!ENVIRONMENTS.includes(rawEnv)) throw badRequest('invalid_environment', `environment ${input.environment} is not known`);
  const cutAt = toInstant(input.cut_at);
  const shipAt = toInstant(input.ship_at);
  if (!cutAt || Number.isNaN(cutAt.getTime()) || !shipAt || Number.isNaN(shipAt.getTime())) {
    throw badRequest('invalid_train_window', 'a train needs valid cut_at and ship_at instants');
  }
  if (cutAt.getTime() >= shipAt.getTime()) throw badRequest('invalid_train_window', 'ship_at must be after cut_at');
  const bakeMinutes = input.bake_minutes === undefined ? 60 : Number(input.bake_minutes);
  if (!Number.isFinite(bakeMinutes) || bakeMinutes < 0) throw badRequest('invalid_bake_minutes', 'bake_minutes must be a non-negative number');
  return {
    id: input.id ?? newId('trn'),
    tenant: String(input.tenant ?? options.tenant ?? 'public'),
    name,
    environment: rawEnv,
    status: 'open',
    release_ids: [],
    release_entries: [],
    services: [],
    cut_at: cutAt.toISOString(),
    ship_at: shipAt.toISOString(),
    bake_minutes: Math.trunc(bakeMinutes),
    created_by: String(input.created_by ?? options.actor ?? 'system'),
    created_at: input.created_at ?? nowIso(options.clock),
    updated_at: null,
    locked_at: null,
    baking_at: null,
    shipping_at: null,
    shipped_at: null,
    aborted_at: null,
    abort_reason: null,
    deployments: [],
  };
}

export function describeTrain(train) {
  return {
    id: train.id,
    name: train.name,
    environment: train.environment,
    status: train.status,
    releases: train.release_ids.length,
    release_ids: [...train.release_ids],
    services: [...train.services],
    cut_at: train.cut_at,
    ship_at: train.ship_at,
    bake_minutes: train.bake_minutes,
    progress: trainProgress(train),
    deployments: [...train.deployments],
    abort_reason: train.abort_reason,
  };
}

function cloneTrain(train) {
  return {
    ...train,
    release_ids: [...train.release_ids],
    release_entries: train.release_entries.map((entry) => ({ ...entry })),
    services: [...train.services],
    deployments: [...train.deployments],
  };
}

export function bakeRemainingMs(train, instant) {
  if (!train?.baking_at || train.bake_minutes <= 0) return 0;
  return Math.max(0, train.bake_minutes * 60000 - diffMilliseconds(train.baking_at, instant));
}

export class TrainBook {
  constructor(options = {}) {
    this.clock = options.clock ?? (() => new Date());
    this.trains = new Map();
  }

  create(input) {
    const train = normalizeTrain(input, { clock: this.clock });
    if (this.trains.has(train.id)) throw conflict('train_exists', `train ${train.id} already exists`);
    const duplicate = [...this.trains.values()].find(
      (entry) => entry.tenant === train.tenant && entry.name === train.name && entry.environment === train.environment && !isTerminalTrain(entry.status),
    );
    if (duplicate) throw conflict('train_duplicate', `active train ${train.name} already exists for ${train.environment}`);
    this.trains.set(train.id, train);
    return cloneTrain(train);
  }

  get(id, tenant) {
    const train = this.trains.get(String(id));
    if (!train || (tenant !== undefined && train.tenant !== tenant)) return undefined;
    return cloneTrain(train);
  }

  require(id, tenant) {
    const train = this.get(id, tenant);
    if (!train) throw notFound(`train ${id}`);
    return train;
  }

  list(options = {}) {
    return [...this.trains.values()]
      .filter((t) => options.tenant === undefined || t.tenant === options.tenant)
      .filter((t) => options.environment === undefined || t.environment === options.environment)
      .filter((t) => options.status === undefined || t.status === options.status)
      .filter((t) => options.service === undefined || t.services.includes(options.service))
      .sort((a, b) => (a.cut_at !== b.cut_at ? (a.cut_at < b.cut_at ? 1 : -1) : a.id < b.id ? -1 : a.id > b.id ? 1 : 0))
      .map(cloneTrain);
  }

  attach(id, release, options = {}) {
    const train = this.require(id, options.tenant);
    if (train.status !== 'open') throw conflict('train_locked', `train ${id} is ${train.status} and cannot accept releases`);
    if (!release?.id) throw badRequest('invalid_release', 'a release is required');
    if (release.tenant !== train.tenant) throw forbidden('release belongs to another tenant');
    if (release.environment !== train.environment) {
      throw conflict('train_environment_mismatch', `release ${release.id} targets ${release.environment}, not ${train.environment}`);
    }
    if (['cancelled', 'rolled_back'].includes(release.status)) throw conflict('release_not_active', `release ${release.id} is ${release.status}`);
    if (train.release_ids.includes(release.id)) throw conflict('release_already_attached', `release ${release.id} is already in train ${id}`);
    if (train.services.includes(release.service)) throw conflict('service_already_in_train', `service ${release.service} already has a release in train ${id}`);
    const entries = [...train.release_entries, { id: release.id, service: release.service }];
    const next = { ...train, release_entries: entries, release_ids: entries.map((e) => e.id), services: [...new Set(entries.map((e) => e.service))].sort(), updated_at: nowIso(this.clock) };
    this.trains.set(train.id, next);
    return cloneTrain(next);
  }

  detach(id, releaseId, options = {}) {
    const train = this.require(id, options.tenant);
    if (train.status !== 'open') throw conflict('train_locked', `train ${id} is ${train.status} and cannot drop releases`);
    const target = String(releaseId);
    if (!train.release_ids.includes(target)) throw notFound(`release ${target} in train ${id}`);
    const entries = train.release_entries.filter((entry) => entry.id !== target);
    const next = { ...train, release_entries: entries, release_ids: entries.map((e) => e.id), services: [...new Set(entries.map((e) => e.service))].sort(), updated_at: nowIso(this.clock) };
    this.trains.set(train.id, next);
    return cloneTrain(next);
  }

  advance(id, options = {}) {
    const train = this.require(id, options.tenant);
    if (isTerminalTrain(train.status)) throw conflict('train_finished', `train ${id} is ${train.status}`);
    const nextState = nextTrainState(train.status);
    if (train.status === 'open' && nextState === 'locked' && train.release_ids.length === 0) {
      throw conflict('train_empty', 'a train needs at least one release before it can be locked');
    }
    if (train.status === 'baking' && nextState === 'shipping' && options.force !== true) {
      const remaining = bakeRemainingMs(train, this.clock());
      if (remaining > 0) throw conflict('bake_incomplete', `train ${id} still needs ${Math.ceil(remaining / 60000)} minute(s) of bake time`);
    }
    const stamp = nowIso(this.clock);
    const next = {
      ...train,
      status: nextState,
      updated_at: stamp,
      [`${nextState}_at`]: stamp,
      deployments: Array.isArray(options.deployments) ? [...options.deployments] : [...train.deployments],
    };
    this.trains.set(train.id, next);
    return cloneTrain(next);
  }

  abort(id, options = {}) {
    const train = this.require(id, options.tenant);
    if (isTerminalTrain(train.status)) throw conflict('train_finished', `train ${id} is ${train.status}`);
    const stamp = nowIso(this.clock);
    const next = { ...train, status: 'aborted', aborted_at: stamp, updated_at: stamp, abort_reason: singleLine(options.reason ?? '') || 'aborted' };
    this.trains.set(train.id, next);
    return cloneTrain(next);
  }

  recordDeployments(id, deploymentIds, options = {}) {
    const train = this.require(id, options.tenant);
    const next = { ...train, deployments: [...(deploymentIds ?? [])], updated_at: nowIso(this.clock) };
    this.trains.set(train.id, next);
    return cloneTrain(next);
  }

  trainsForRelease(releaseId, tenant) {
    const target = String(releaseId);
    return this.list({ tenant }).filter((train) => train.release_ids.includes(target));
  }

  summary(tenant) {
    const items = this.list({ tenant });
    const byStatus = {};
    const byEnvironment = {};
    let attached = 0;
    for (const train of items) {
      byStatus[train.status] = (byStatus[train.status] ?? 0) + 1;
      byEnvironment[train.environment] = (byEnvironment[train.environment] ?? 0) + 1;
      attached += train.release_ids.length;
    }
    return { trains: items.length, attached, byStatus, byEnvironment };
  }

  stats() {
    return this.summary();
  }
}

export function evaluateTrainReadiness(train, releases, context = {}) {
  const releaseList = Array.isArray(releases) ? releases : releases?.list?.({ tenant: train.tenant }) ?? [];
  const byId = new Map(releaseList.map((release) => [release.id, release]));
  const at = toInstant(context.at ?? train.ship_at) ?? toInstant(context.clock?.() ?? new Date());
  const blockers = [];

  const activeFreeze = context.freezes?.active?.(train.environment, at);
  if (activeFreeze && context.override !== true) {
    blockers.push({ code: 'change_freeze', message: `${train.environment} is frozen until ${activeFreeze.to}`, reason: activeFreeze.reason, until: activeFreeze.to });
  }

  const allIncidents = Array.isArray(context.incidents) ? context.incidents : context.incidents?.list?.({ state: 'open' }) ?? [];
  const openBlocking = allIncidents.filter(
    (inc) => inc.state === 'open' && isBlocking(inc.severity) && (inc.tenant === undefined || inc.tenant === train.tenant),
  );

  const releaseReports = train.release_ids.map((releaseId) => {
    const release = byId.get(releaseId);
    const issues = [];
    if (!release) {
      issues.push({ code: 'release_missing', release: releaseId, message: `release ${releaseId} does not exist` });
      blockers.push(...issues);
      return { release: releaseId, service: null, version: null, ready: false, issues };
    }
    if (['cancelled', 'rolled_back'].includes(release.status)) {
      issues.push({ code: 'release_not_active', release: release.id, message: `release ${release.id} is ${release.status}` });
    }
    if (release.environment !== train.environment) {
      issues.push({ code: 'train_environment_mismatch', release: release.id, message: `release ${release.id} targets ${release.environment}, not ${train.environment}` });
    }
    if (train.environment === 'production') {
      for (const inc of openBlocking.filter((entry) => entry.service === release.service)) {
        issues.push({ code: 'blocking_incident', release: release.id, service: release.service, incident: inc.id, message: `open ${inc.severity} incident on ${release.service}` });
      }
    }
    if (context.policies?.check) {
      const decision = context.policies.check('deploy', train.environment, {
        role: context.role ?? 'releaser',
        channel: release.channel,
        freeze: Boolean(activeFreeze),
        override: context.override === true,
        approvals: context.approvals,
      });
      if (decision && decision.allowed === false) {
        issues.push({ code: 'policy_refused', release: release.id, message: decision.reasons[0] ?? 'policy refused', reasons: decision.reasons });
      }
    }
    blockers.push(...issues);
    return { release: release.id, service: release.service, version: release.version, ready: issues.length === 0, issues };
  });

  return { train: train.id, environment: train.environment, evaluated_at: at.toISOString(), ready: blockers.length === 0, state: blockers.length === 0 ? 'go' : 'hold', blockers, releases: releaseReports };
}
