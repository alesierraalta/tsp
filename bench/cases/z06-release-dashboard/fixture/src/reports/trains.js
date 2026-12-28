import { EXPORT_FORMATS, manifestFor, renderRows, toCsv } from './export.js';
import { diffMinutes, weekKey } from '../util/time.js';
import { sortBy } from '../util/collections.js';
import { badRequest } from '../util/errors.js';

const CONTENT_TYPES = {
  csv: 'text/csv; charset=utf-8',
  ndjson: 'application/x-ndjson; charset=utf-8',
  json: 'application/json; charset=utf-8',
};

export function trainRows(trains) {
  return (trains ?? []).map((train) => ({
    id: train.id,
    name: train.name,
    environment: train.environment,
    status: train.status,
    releases: (train.release_ids ?? []).length,
    services: [...(train.services ?? [])].sort(),
    cut_at: train.cut_at,
    ship_at: train.ship_at,
    bake_minutes: train.bake_minutes,
    abort_reason: train.abort_reason ?? '',
  }));
}

export function trainSummary(trains) {
  const list = trains ?? [];
  const byStatus = {};
  const byEnvironment = {};
  let totalReleases = 0;
  let totalBake = 0;
  for (const train of list) {
    byStatus[train.status] = (byStatus[train.status] ?? 0) + 1;
    byEnvironment[train.environment] = (byEnvironment[train.environment] ?? 0) + 1;
    totalReleases += (train.release_ids ?? []).length;
    totalBake += Number(train.bake_minutes ?? 0);
  }
  return {
    trains: list.length,
    releases: totalReleases,
    mean_bake_minutes: list.length === 0 ? 0 : Math.round((totalBake / list.length) * 100) / 100,
    byStatus,
    byEnvironment,
  };
}

export function trainExport(trains, format = 'csv', options = {}) {
  const chosen = String(format ?? 'csv').toLowerCase();
  if (!EXPORT_FORMATS.includes(chosen)) throw badRequest('invalid_format', `export format ${format} is not supported`);
  const rows = trainRows(trains);
  const text = renderRows(rows, chosen);
  return { format: chosen, content_type: CONTENT_TYPES[chosen], text, manifest: manifestFor('trains', rows, chosen, { now: options.now }) };
}

export function trainScheduleTable(trains) {
  const weeks = new Map();
  for (const train of trains ?? []) {
    const week = weekKey(train.cut_at);
    if (!week) continue;
    const bucket = weeks.get(week) ?? { week, trains: 0, releases: 0, environments: new Set() };
    bucket.trains += 1;
    bucket.releases += (train.release_ids ?? []).length;
    bucket.environments.add(train.environment);
    weeks.set(week, bucket);
  }
  return [...weeks.values()]
    .map((bucket) => ({ week: bucket.week, trains: bucket.trains, releases: bucket.releases, environments: [...bucket.environments].sort() }))
    .sort((left, right) => (left.week < right.week ? -1 : left.week > right.week ? 1 : 0));
}

export function trainDurationReport(trains) {
  return sortBy(trains ?? [], (train) => train.cut_at, 'asc').map((train) => {
    const windowMinutes = Math.max(0, diffMinutes(train.cut_at, train.ship_at));
    const bakeMinutes = Math.max(0, Number(train.bake_minutes ?? 0));
    return {
      id: train.id,
      name: train.name,
      environment: train.environment,
      window_minutes: windowMinutes,
      bake_minutes: bakeMinutes,
      bake_share: windowMinutes === 0 ? 0 : Math.round((bakeMinutes / windowMinutes) * 10000) / 100,
      elapsed_minutes: train.shipped_at ? Math.max(0, diffMinutes(train.created_at, train.shipped_at)) : null,
    };
  });
}

export function trainReadinessCsv(readiness) {
  const rows = (readiness?.releases ?? []).map((entry) => ({
    train: readiness.train,
    environment: readiness.environment,
    release: entry.release,
    service: entry.service ?? '',
    version: entry.version ?? '',
    ready: entry.ready ? 'yes' : 'no',
    issues: entry.issues.map((issue) => issue.code),
  }));
  return toCsv(rows, ['train', 'environment', 'release', 'service', 'version', 'ready', 'issues']);
}
