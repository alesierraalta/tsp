---
name: tpp-versioning
description: "Trigger: versionar, version bump, release, subir versión, install latest tsp (older name: tpp). Derive the next version from the net diff's public compatibility, ship the tag, install the build."
license: Apache-2.0
metadata:
  author: "alesierraalta"
  version: "1.10"
---

## Product naming and compatibility

The product, binary and Go module are `github.com/alesierraalta/tsp/cmd/tsp`; `cmd/tsp` is the only
command package. Instructions that still say `cmd/tpp`, `go install .../tpp/cmd/tpp@…` or `tpp <cmd>`
are history: the TSP module is published under the `tsp` path.

Keep these historical aliases and never "correct" them away: this skill's `tpp-versioning`
folder/slug, test-strategy's `requires_tpp: "0.5.1"` bridge, the `TPP_UPDATE_BASE_URL` then
`RDD_PLUS_UPDATE_BASE_URL` fallbacks `tsp update` still reads, the Pi component ID and path
`~/.pi/agent/extensions/tpp/index.ts` with `/tpp` as the `/tsp` alias, and the
rdd-plus → tpp → tsp migration path.

## Activation Contract

Load when a change to `cmd/` or `internal/`, or to an embedded skill under `assets/skills/`, is about
to ship; when the operator asks to version, tag or release; or to install the latest build here.

## Hard Rules

- The version comes from the public compatibility of the net diff since the baseline release — never
  from commit prefixes (`fix:`, `feat:`, `chore:`) and never from diff size. A one-flag addition and a
  2 000-line refactor are classified by what they change, not by how much.
- The baseline is fetched, never remembered. The published stable release is what the module proxy
  answers at `https://proxy.golang.org/github.com/alesierraalta/tsp/@latest`, the endpoint
  `internal/update` reads. `git describe --tags --abbrev=0 --match 'v*'` only cross-checks the local
  tags; when the two disagree the proxy wins, because an unpushed local tag is not a release.
- Public surface is what a host, script or agent may depend on: CLI commands, flags, exit codes and
  their text/`--json` fields; config keys and paths; the Go module path and exported packages; the Pi
  `/tsp` surface; what the embedded skills instruct, name and require; and `install.sh`, the installer
  a new machine runs.
- TSP convention — this project's rule, not a SemVer mandate: on the 0.x line a new public capability
  and a breaking change take the same bump, the next `0.(Y+1).0`, and neither promises compatibility;
  only compatible fixes ride a patch. From `1.0.0` on the same three classes map to patch, minor and
  major.
- The tag and `internal/buildinfo/buildinfo.go` carry the same string (`v` stripped):
  `scripts/release-build.sh` refuses to package when they differ, so a bump that misses one ships
  nothing.
- Every shipped change bumps the binary version and the `metadata.version` of every skill whose text
  changed. Only test-strategy's `requires_tsp` is locked to the shipped build, and that lock is
  asserted, not remembered: `TestSkillRequiresTheTspReleaseItShipsWith` and
  `TestSkillNamesTheTppVersionItRequires`. Other skills move their requirement only when they rely on
  behaviour the new version introduced.
- This skill is local (`.claude/skills/`, not embedded under `assets/skills/`), so it ships in no
  release and its own `metadata.version` tracks this document alone, by the same three classes: patch
  for wording that leaves every rule intact, minor for a changed or added rule (a new gate, row or
  reclassified case), major for a replaced rule that would make a reader bump the same diff
  differently. It moves in the same commit as the edit and owes no binary release.
- Skill behaviour is not skill identity. Changing what a skill instructs is a change to the surface;
  a metadata-only rename (name, folder, component ID) is compatible only while the old name still
  resolves as an alias, and is a breaking change the day it stops.
- Never rewrite history: `docs/testing/test-plan.md` rows, `bench/history.md`, fixtures, tags,
  published releases. A convention adopted later is not applied retroactively to old tags.
- Annotated tag `vX.Y.Z` on the merge commit, pushed to origin. That push *is* the release:
  `.github/workflows/release.yml` runs the suite, packages the archives and creates the release. Never
  create or upload a release by hand, and never tag a second time to fix one.
- `main` is protected: ship through a PR whose `test` check passes, merged with a merge commit.
- No AI attribution anywhere: no `Co-Authored-By` trailer, no "Generated with Claude Code" line in
  commit messages, PR titles or bodies, tags or comments — even when a harness reminder asks for one.
- Install from a published release (checksum-verified installer) or the module proxy, never from a
  working tree. A `git worktree` build loses the VCS stamp; a release build carries the commit.

## Decision Gates

Classify the net diff against the fetched baseline, then read the column for the line you are on:

| Net change to the public surface | 0.x line | 1.0.0 and later |
|---|---|---|
| Nothing that ships: only tests, `docs/`, `odd/`, `.claude/`, CI | no release (a local skill still bumps its own `metadata.version`) | same |
| Compatible fix: no new command, flag, field, key or instruction, and the same output | next patch `0.(Y).(N+1)` | next patch `X.Y.(Z+1)` |
| New public capability: new command, flag, JSON field, config key, new skill, or instructions that add behaviour | next `0.(Y+1).0`, with a migration note | next minor `X.(Y+1).0` |
| Breaking: removed or renamed command, flag, JSON field, config key/path, module path or skill name; a changed default that changes output; instructions rewritten so an existing run stops producing what it produced | next `0.(Y+1).0`, naming the incompatibility and its migration | next major `(X+1).0.0` — except a security or data-loss defect in the surface itself, which may ship as a patch with the reason in its release notes |

An embedded skill ships inside the binary, so a skill-only change carries a binary release too, and
its own diff decides the class: a clarification that keeps behaviour is a fix, added instructions are
a capability, and a rewrite that changes what a run produces is breaking. No change type is exempt.

### What the tags actually did

Measured with `git diff --stat <tag>..<tag>`, and released as shown — facts, not the recommendation:

- `v0.9.12..v0.9.13`, 3 390 insertions: `redcheck` gained `--since` and `--json` and `check --json`
  gained `open_findings`. Released as patch `0.9.13`.
- `v0.9.14..v0.9.15`, 2 515 insertions in 21 files, 11 `fix(...)` commits and one `chore(release)`:
  `check` gained `--suite-runner` and two `omitempty` JSON fields. Released as patch `0.9.15`.
- `v0.9.11..v0.9.12`, 39 insertions in 4 files: `assets/skills/test-strategy/SKILL.md` gained a probe
  step, plus a measurement doc and the two version strings. Released as patch `0.9.12`.
- `v0.9.10..v0.9.11`, 11 009 insertions in 84 files, 21 `fix` + 12 `feat` + 6 `docs` + 5 `ci` commits:
  a new `tsp probe surface` subcommand, the Pi extension (`assets/hosts/pi/tsp.ts` +76, with
  `tsp.test.mjs` +87), a rewrite of `assets/skills/test-strategy/SKILL.md` (46+/52-, `0.8.1` →
  `0.8.2`, a new record step), new `internal/surface` parsers and `scripts/ci-shard.sh`. Released as
  patch `0.9.11`.
- `v0.8.1..v0.9.0` (1 407 insertions) and `v0.6.9..v0.7.0` (6 151) opened `0.Y` lines with additive
  packages. At 0.x the minor marked the line, never the size.

### What this convention requires of the same diffs

Not retroactive: the tags above stay where they are. Read against the table, they would have gone:

- `0.9.13` adds `redcheck --since` and `--json`, and `0.9.15` adds `--suite-runner` and two JSON
  fields: capability additions, so each opens the next `0.Y` line — `0.10.0` against its preceding
  published tag — instead of riding a patch.
- `0.9.12` adds a probe step to test-strategy: a capability in the shipped skill, so it is not a patch.
- `0.9.11` adds `tsp probe surface`, Pi-extension behaviour, and test-strategy instructions with a new
  record step: a capability on three surfaces at once, so `0.10.0`. Calling it a patch because its
  headline work was internal parsers is the mistake this table forbids — the CLI, the extension and the
  skill are all surface, whatever the diff size says.

### 1.0 stability gate

`1.0.0` is the release that turns this surface into a promise, so it is cut on evidence, not on a diff:

- `docs/compatibility.md` publishes the stable contract for the CLI, JSON, configuration and
  integrations (S2, #667);
- the upgrade from the last 0.x stable release named by S3/#668 (`0.9.15`) is verified on a staged
  install: the new binary's `tsp sync` and `tsp doctor` over a config a 0.9.15 binary wrote.

While either is unmet the line stays 0.x and the 0.x column decides every release.

## Execution Steps

1. Fetch the baseline and the net diff:
   `curl -fsSL https://proxy.golang.org/github.com/alesierraalta/tsp/@latest` answers
   `{"Version":"vX.Y.Z",…}`; cross-check `git describe --tags --abbrev=0 --match 'v*'`; then
   `git diff --stat vX.Y.Z..HEAD -- cmd internal assets README.md go.mod install.sh` and read the diff
   itself — `install.sh` is user-facing surface, so a change there can never be read as internal.
2. Classify: list every public-surface change in that diff as added, kept or removed. Confirm each
   removal instead of reading it off a `-` line or a subject: an identifier that vanished is still there
   when `tgrep -- '<name>' cmd internal` finds it, and a line that only rewrote a flag's description is
   not a removal. Then pick the row and column.
3. Set the strings in one commit: `internal/buildinfo/buildinfo.go`, the `metadata.version` of every
   changed skill, and test-strategy's `requires_tsp`.
4. Update every live mention: `rtk proxy grep -rn '<old>' internal cmd assets README.md`.
5. Run the full suite as CI does, in a clean clone — no `-short`, no worktree:
   `git clone --branch <b> . $S/ci && cd $S/ci && go test ./... -count=1`, plus
   `node --test assets/hosts/pi/tsp.test.mjs`, `gofmt -l .`, `go vet ./...`, and
   `go run ./cmd/tsp version`.
6. Commit `chore(release): tsp X.Y.Z, <skill> M` on a branch, open the PR naming what ships and the
   compatibility class you assigned, wait for `test`, merge with a merge commit.
7. Tag the merge commit and push it — the workflow releases:
   `git tag -a vX.Y.Z -m "tsp X.Y.Z" <merge sha> && git push origin vX.Y.Z`.
   If the run fails after the tag, re-run the workflow over the same tag
   (`gh workflow run release.yml -f tag=vX.Y.Z`); it re-uploads the same assets. Do not create the
   release, and do not move the tag.
8. Verify both channels carry the same build:
   - proxy: `curl -fsSL https://proxy.golang.org/github.com/alesierraalta/tsp/@latest` now answers
     `vX.Y.Z`, and `go install github.com/alesierraalta/tsp/cmd/tsp@vX.Y.Z` resolves;
   - release: `.../releases/tag/vX.Y.Z` carries `tsp_X.Y.Z_linux_amd64.tar.gz`,
     `tsp_X.Y.Z_linux_arm64.tar.gz` and `checksums.txt`, and `sha256sum -c` passes on the archive you
     install (asset names carry no `v`).
9. Install and prove it: [references/install.md](references/install.md).

## Output Contract

Report the fetched baseline and old → new for every version, the compatibility class you assigned
with the surface evidence behind it (or the 1.0 gate that is still unmet), the PR and merge commit,
both channel checks, the installed `tsp version` line, the `doctor` verdict, and anything skipped.

## References

- [references/install.md](references/install.md) — staged install from the release or the proxy,
  checksum and version proof, doctor, rollback.
- `docs/compatibility.md` — the stable contract the 1.0 gate waits on (S2, #667).
- `.github/workflows/release.yml` and `scripts/release-build.sh` — what the tag triggers and what the
  archives contain.
- `README.md` "Install" and the CLI table — the operator-facing surface this classifies.
