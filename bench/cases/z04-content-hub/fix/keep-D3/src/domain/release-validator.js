import { slugify } from '../util/text.js';
import { windowContains } from '../schedule/windows.js';
import { canTransition } from './publishing.js';
import { MAX_ENTRY_BYTES, sizeOfValues, validateEntry } from './validation.js';
import { canReleaseTransition } from './releases.js';

/**
 * Computes the slug a member entry will carry once its staged values are applied.
 */
export function effectiveSlug(entry, staged = {}) {
  const explicit = staged?.slug === undefined ? '' : String(staged.slug).trim();
  if (explicit !== '') return slugify(explicit);
  if (staged?.title !== undefined) return slugify(String(staged.title));
  return entry.slug;
}

/**
 * Validates that a release satisfies the schema, transition, locale, baseline-version,
 * and per-(type, locale) slug-uniqueness rules enforced when publishing.
 */
export function validateRelease(release, deps = {}) {
  const { entries, schemas, locales, clock = () => new Date(), blackoutWindows = [] } = deps;
  const issues = [];
  const memberReports = [];
  const claimed = new Map();

  if (!canReleaseTransition(release.status, 'published')) {
    issues.push({ code: 'invalid_release_status', entry_id: null, message: `a ${release.status} release cannot be published` });
  }
  if (release.entries.length === 0) {
    issues.push({ code: 'empty_release', entry_id: null, message: 'release contains no entries' });
  }
  if (release.publish_at) {
    const blocked = blackoutWindows.find((window) => windowContains(window, release.publish_at));
    if (blocked) issues.push({ code: 'blackout_window', entry_id: null, message: `publish_at falls inside blackout window ${blocked.from} to ${blocked.to}` });
  }

  for (const member of release.entries) {
    const entryIssues = [];
    const entry = entries.store.get('entries', member.entry_id);
    if (!entry) {
      entryIssues.push({ code: 'missing_entry', entry_id: member.entry_id, message: `entry ${member.entry_id} no longer exists` });
      issues.push(...entryIssues);
      memberReports.push({ entry_id: member.entry_id, ok: false, issues: entryIssues });
      continue;
    }
    if (!schemas.has(entry.type)) {
      entryIssues.push({ code: 'missing_schema', entry_id: entry.id, message: `content type ${entry.type} no longer exists` });
      issues.push(...entryIssues);
      memberReports.push({ entry_id: entry.id, ok: false, issues: entryIssues });
      continue;
    }

    const schema = schemas.get(entry.type);
    if (locales && !locales.has(entry.locale)) {
      entryIssues.push({ code: 'invalid_locale', entry_id: entry.id, message: `locale ${entry.locale} is not enabled` });
    }
    if (entry.version !== member.base_version) {
      entryIssues.push({ code: 'version_conflict', entry_id: entry.id, message: `entry ${entry.slug} changed from version ${member.base_version} to ${entry.version}` });
    }
    if (!canTransition(entry.status, 'published')) {
      entryIssues.push({ code: 'invalid_transition', entry_id: entry.id, message: `a ${entry.status} entry cannot become published` });
    }

    const staged = member.staged_values ?? {};
    const hasStaged = Object.keys(staged).length > 0;
    const nextSlug = effectiveSlug(entry, staged);
    const candidateValues = hasStaged ? { ...entry.values, ...staged, slug: nextSlug } : entry.values;
    const check = validateEntry(schema, candidateValues, hasStaged && !schema.draft_and_publish ? { partial: true } : {});
    if (!check.ok) {
      for (const problem of check.errors) {
        entryIssues.push({ code: 'invalid_entry', entry_id: entry.id, field: problem.field, message: problem.message });
      }
    }
    if (sizeOfValues(candidateValues) > MAX_ENTRY_BYTES) {
      entryIssues.push({ code: 'entry_too_large', entry_id: entry.id, message: `entry ${entry.slug} exceeds ${MAX_ENTRY_BYTES} bytes` });
    }

    const slugKey = `${entry.type}\u0000${entry.locale}\u0000${nextSlug}`;
    const existingOwner = claimed.get(slugKey);
    if (existingOwner) {
      entryIssues.push({ code: 'duplicate_slug', entry_id: entry.id, message: `slug ${nextSlug} conflicts with entry ${existingOwner} in the same release (${entry.type}, ${entry.locale})` });
    } else {
      claimed.set(slugKey, entry.id);
      const clash = entries.store.findOne(
        'entries',
        (other) => other.type === entry.type && other.locale === entry.locale && other.slug === nextSlug && other.id !== entry.id,
      );
      if (clash) {
        entryIssues.push({ code: 'duplicate_slug', entry_id: entry.id, message: `slug ${nextSlug} already exists in ${entry.type} (${entry.locale})` });
      }
    }
    issues.push(...entryIssues);
    memberReports.push({ entry_id: entry.id, slug: nextSlug, ok: entryIssues.length === 0, issues: entryIssues });
  }

  return { ok: issues.length === 0, release_id: release.id, status: release.status, checked_at: new Date(clock()).toISOString(), issues, member_reports: memberReports };
}

export function summarizeValidation(report) {
  const byCode = {};
  for (const issue of report.issues) byCode[issue.code] = (byCode[issue.code] ?? 0) + 1;
  return { ok: report.ok, release_id: report.release_id, issue_count: report.issues.length, by_code: byCode };
}

export function releaseReadiness(release, deps = {}) {
  const report = validateRelease(release, deps);
  return { ready: report.ok, total_entries: release.entries.length, issue_count: report.issues.length, issues: report.issues, checked_at: report.checked_at };
}
