# Operations

## Reading the trail

`GET /api/admin/audit` returns the entries of the caller's tenant, newest first. Every entry carries
a sequence number, the acting subject, the action, the object and the outcome (`ok`, `refused`,
`failed`). A refusal is recorded with the same weight as a success: an operator investigating an
incident reads what was attempted, not only what succeeded.

`POST /api/admin/purge` empties the trail of the caller's tenant and records that it did. The
record is the only entry the purge leaves behind.

## Reindexing

`POST /api/admin/reindex?prefix=documents` walks the object tree under the prefix and adds metadata
for objects the index does not carry. The walk goes through the vault, so a prefix outside the root
is refused before the walk starts, and an index is never rebuilt from a directory the service does
not serve.

The index is in memory. A restart starts from an empty index, so a deployment that keeps objects
across restarts runs the reindex once after the process comes up.

## Limits

The page size and the maximum upload are configuration, and the service refuses to start when they
are above the hard ceilings in `internal/config/limits.go`. Raising the ceilings is a code change on
purpose: a page of a hundred thousand rows and a one-gigabyte body are the two ways a document
service runs out of memory.

## Tenants

Tenant ids are configuration. A token naming a tenant the configuration does not carry is refused
with `403`, not mapped onto a default tenant: a request that names an unknown tenant has no
documents, and answering it with another tenant's set is the one mistake a metadata service cannot
make quietly.

## Content types

An object is served with the media type its extension names, and an extension the service does not
know is served as `application/octet-stream`. A stored `.html` object is therefore downloaded, never
rendered: the preview page is the only place document text reaches a browser as markup, and it
escapes it.

## Share links

`POST /api/documents/{id}/shares` creates an expiring read-only link for a document in the caller's
tenant. Omitting `ttl_seconds` defaults to 24 hours (maximum 30 days); omitting `max_uses` leaves
uses unlimited (maximum 1000). A tenant may hold up to 500 active share links at a time. The raw
token is returned only once in the creation response; the store retains only its SHA-256 digest.

Deleting a document revokes all of its share links so an old URL cannot continue serving content
after deletion. `GET /s/{token}` renders an escaped HTML view, and `GET /s/{token}/download`
streams the object as an attachment when `allow_download` is true, supporting byte ranges and
following the content-type rule above. `GET /api/shares.csv` exports the tenant's share inventory
with spreadsheet formulas neutralized.
