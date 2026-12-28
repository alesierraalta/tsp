import { escapeAttr, escapeText, attrPair, element } from './escaping.js';
import { page, section, twoColumn, empty } from './layout.js';
import { card, statRow, progress } from './components.js';
import { table, emptyTable } from './tables.js';
import { renderEnvironmentTag, renderKeyValue, renderStatusPill } from './partials.js';
import { formatNumber } from '../util/numbers.js';
import { trainProgress } from '../domain/trains.js';

export function trainLink(train) {
  return `<a class="train-link" href="/trains/${encodeURIComponent(train.id)}" title="${escapeText(train.name)}">${escapeText(train.name)}</a>`;
}

export function trainColumns() {
  return [
    { key: 'name', label: 'Train', render: (row) => trainLink(row) },
    { key: 'environment', label: 'Environment', render: (row) => renderEnvironmentTag({ name: row.environment }) },
    { key: 'status', label: 'Status', render: (row) => renderStatusPill(row.status) },
    { key: 'releases', label: 'Releases', render: (row) => escapeText(formatNumber((row.release_ids ?? []).length)) },
    { key: 'ship_at', label: 'Ship At' },
  ];
}

export function trainsTable(trains) {
  const list = trains ?? [];
  return list.length === 0 ? emptyTable('No release trains scheduled.') : table(trainColumns(), list);
}

export function trainReadinessPanel(readiness) {
  if (!readiness) return section('readiness', empty('No readiness report available.'));
  const badge = element('span', { class: `badge readiness ${readiness.state}`, 'data-readiness': readiness.state }, escapeText(`Readiness: ${readiness.state}`));
  const blockers = readiness.blockers ?? [];
  const body =
    blockers.length === 0
      ? `${badge}<p class="ok">All release checks passed.</p>`
      : `${badge}<ul class="blockers">${blockers.map((b) => `<li ${attrPair('data-blocker', b.code)}>${escapeText(b.message)}</li>`).join('')}</ul>`;
  return section('readiness', card('Readiness', body));
}

export function trainReleasesPanel(releases) {
  const list = releases ?? [];
  if (list.length === 0) return section('releases', empty('No releases attached to this train.'));
  const items = list.map((r) => `<li ${attrPair('data-release', r.id)}>${escapeText(r.service)} ${escapeText(r.version)} ${renderStatusPill(r.status)}</li>`);
  return section('releases', card('Attached releases', `<ul class="train-releases">${items.join('')}</ul>`));
}

export function trainPage(train, options = {}) {
  const overview = section(
    'overview',
    [
      `<p>${trainLink(train)} ${renderEnvironmentTag({ name: train.environment })} ${renderStatusPill(train.status)}</p>`,
      progress(trainProgress(train), 100),
      renderKeyValue({ cut_at: train.cut_at, ship_at: train.ship_at, bake_minutes: `${train.bake_minutes}m`, releases: (train.release_ids ?? []).length }),
      train.abort_reason ? `<p class="abort-reason" ${attrPair('data-reason', train.abort_reason)}>${escapeText(train.abort_reason)}</p>` : '',
    ].filter(Boolean).join(''),
  );
  return page({
    title: train.name,
    subtitle: `${train.environment} train (${train.status})`,
    section: 'releases',
    tenant: options.tenant ?? train.tenant,
    body: twoColumn(`${overview}${trainReleasesPanel(options.releases ?? [])}`, trainReadinessPanel(options.readiness)),
  });
}

export function trainsPage(trains, options = {}) {
  const list = trains ?? [];
  const summary = section(
    'summary',
    statRow([
      { label: 'trains', value: list.length, format: formatNumber },
      { label: 'open', value: list.filter((t) => t.status === 'open').length, format: formatNumber },
      { label: 'shipping', value: list.filter((t) => t.status === 'shipping').length, format: formatNumber },
      { label: 'shipped', value: list.filter((t) => t.status === 'shipped').length, format: formatNumber },
    ]),
  );
  return page({
    title: 'Release trains',
    subtitle: `${formatNumber(list.length)} scheduled train(s)`,
    section: 'releases',
    tenant: options.tenant,
    body: `${summary}${section('trains', trainsTable(list))}`,
  });
}

export function trainStatusOption(train) {
  return `<option ${attrPair('value', train.id)} data-status="${escapeAttr(train.status)}">${escapeText(train.name)}</option>`;
}
