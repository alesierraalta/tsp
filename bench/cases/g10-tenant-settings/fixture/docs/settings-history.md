# Settings history, presets, and schedules

The gateway keeps an immutable history of tenant settings changes and provides reusable presets and
scheduled updates built on top of `SettingsService` and `RevisionService`.

## Revisions and rollbacks

When a tenant settings change is applied through `PUT /tenants/:id/settings`,
`PATCH /tenants/:id/settings/features`, `POST /tenants/:id/settings/reset`, or `RevisionService`, the
service ensures a baseline revision exists capturing the pre-change settings and appends a new revision
with a monotonically increasing `version` number starting at `1`.

- `GET /tenants/:id/settings/revisions` lists revisions newest first with `limit` and `offset` pagination.
- `GET /tenants/:id/settings/revisions/:version` fetches a single revision snapshot.
- `GET /tenants/:id/settings/diff?from=&to=` computes the minimal nested patch and sorted list of changed
  paths between two recorded versions.
- `POST /tenants/:id/settings/revisions/:version/rollback` restores that revision's exact settings
  snapshot and appends a new revision recording `rolled_back_from`. Rolling back to any recorded revision
  restores that revision's exact settings snapshot and appends a new revision.
- `GET /tenants/:id/settings/export` returns a portable `tenant-settings-bundle/v1` JSON document with
  the tenant metadata, current settings, and full revision history in ascending version order.

All returned snapshots are deep copies so mutating a response never alters stored revisions or live
tenant settings. `RevisionService.prune(tenantId, keep)` removes older revisions while keeping at least
`keep` newest entries (minimum `1`) so version numbers remain monotonic.

## Presets and bulk rollout

Presets are named partial tenant settings patches managed by platform operators. Each preset is
validated against the tenant settings schema when created or updated and stored as a partial patch so
applying it leaves unrelated tenant settings intact.

- `POST /settings/presets` creates a preset with `name`, `patch`, and optional `description`.
- `GET /settings/presets` lists presets ordered by slug, with optional substring filter `q`.
- `PUT /settings/presets/:id` and `DELETE /settings/presets/:id` update or remove a preset without
  affecting tenants that previously applied it.
- `POST /settings/presets/:id/preview` computes `{ before, after, diff, summary, changed }` without
  changing stored settings or revision history.
- `POST /settings/presets/:id/apply` applies the preset to a single `tenant_id` and records a revision.
- `POST /settings/presets/:id/apply-many` applies the preset to an array of `tenant_ids`. Applying a
  preset to multiple tenants is all-or-nothing: if any tenant does not exist or validation fails, no
  tenant's settings or revision history are changed. Duplicate tenant ids are applied once in
  first-seen order.

## Scheduled changes

Tenant admins can schedule partial settings patches to take effect at a future ISO-8601 timestamp
(`effective_at`). Patches are validated against the tenant schema when scheduled and applied against
the tenant's current settings when executed so unrelated changes made in the meantime are preserved.

- `POST /tenants/:id/settings/schedules` creates a pending schedule with `patch`, `effective_at`, and
  optional `reason`. The timestamp must be a valid ISO-8601 date strictly in the future.
- `GET /tenants/:id/settings/schedules` lists schedules for the tenant ordered by creation time
  descending, with optional `status` filter.
- `DELETE /settings/schedules/:id` cancels a pending schedule. Cancelling an already applied or
  cancelled schedule returns `409 conflict`.
- `POST /settings/schedules/run` executes all pending schedules whose `effective_at` is at or before
  the optional `at` timestamp (defaulting to the gateway clock). Due schedules are applied in
  chronological order of `effective_at` (with ties broken by creation order), so later scheduled times
  overwrite earlier ones. Schedules whose tenant no longer exists are marked `skipped`.
