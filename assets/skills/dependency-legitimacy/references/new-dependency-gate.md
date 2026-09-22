# The gate — run in order, stop at the first failure

Why this exists in this form: Spracklen et al. (2025, [arXiv:2406.10279v3](https://arxiv.org/abs/2406.10279)) found that 5.2% of commercial-model suggestions and 21.7% of open-source-model suggestions were non-existent across 576,000 samples. These are sourced non-existence observations, not recurrence or incidence claims. Treat a model-suggested name as unverified until the registry and the library's own documentation agree.

## G0 — Do we need it at all?

Can the standard library do it? Does a dependency already in the tree do it? Is it twenty
lines we would understand and own? A dependency is permanent, transitive and someone
else's security posture. Reject here whenever you honestly can.

## G1 — Is this the CANONICAL name?

Open the library's own current documentation and copy the install command from there.
Not from memory, not from a model, not from a blog. Then compare character by character.

Red shapes: the name is a shortened or "obvious" form of the real one
(`unused-imports` vs `eslint-plugin-unused-imports` — a documented real case); it differs
by one character from a very popular package; it uses a different separator (`-` vs `_`,
scoped vs unscoped); the org/scope is not the one the project actually publishes under.

## G2 — Does it exist, and what is its history?

Query the registry metadata WITHOUT installing:

```bash
npm view <pkg> time versions maintainers repository dist.tarball
pip index versions <pkg>            # or the JSON API: https://pypi.org/pypi/<pkg>/json
```

Read: creation date · number of versions · date of the last publish · maintainer count ·
download volume · description quality. **Red flags**: created days or weeks ago · a single
version · no repository field · a generic or machine-written description · a download
count that does not match how "well known" the name felt to you · a maintainer with no
other packages.

A name that feels familiar plus a package created last month is the exact signature of a
squat on a hallucination.

## G3 — Cross-registry check

Look the same name up in the other ecosystems. A meaningful share of names hallucinated
for Python exist on npm and vice versa, so a same-name result deserves investigation. Compare
publisher, repository, versions, artifacts, and ownership; unrelated content is an
investigation signal, not a stop rule or proof of attack by itself.

## G4 — Does the linked repository match?

Follow the repository field. The repo must exist, correspond to the package, and be the
same one the official docs point to. Check activity, issues, release history. A package
pointing at a popular repo it has nothing to do with is a common disguise.

## G5 — Provenance and attestation

Prefer packages published through trusted publishing with signed provenance — a
cryptographic link between the published artifact, the source commit and the CI workflow
that built it. Record artifact digest and compare it with lockfile integrity; match the
release tag to the source commit; and verify publisher identity. For npm, verify provenance
against the expected repository and workflow; for PyPI, verify a PEP 740 attestation as
`VERIFIED` against that same expected repository and workflow, not merely that an attestation
exists. Review maintainer or repository ownership changes and the install-script diff on a
version bump.

```bash
npm audit signatures
```

Absence of provenance is not proof of compromise, but an identity or artifact mismatch is
evidence to stop and investigate.

## G6 — Known vulnerabilities

```bash
osv-scanner scan source -r .        # any ecosystem
pip-audit                            # Python; queries OSV/PyPA/GitHub advisories
npm audit                            # complete resulting tree
```

Run it on the whole resulting tree, not just the direct package. `npm audit --omit=dev` is
only a production-only view: it can skip build and CI dependencies that execute code, so
use it only as an additional tradeoff view, never as the complete scan.

## G7 — License

Verify the license and that it matches the project's policy, including transitively.
Copyleft arriving through a transitive dependency is a real and expensive surprise.

## G8 — Install safely

Inspect metadata and downloaded artifacts before installation:

```bash
npm pack <pkg>@<exact-version> --ignore-scripts
pip download --no-deps <pkg>==<exact-version>
```

Do not use `pip install --no-deps` on the host as a safety control: build backends can still
execute. Install only in an ephemeral isolated environment; keep npm's `--ignore-scripts`
as one layer, not the whole gate. Then pin the exact version, commit the lockfile, and
re-run the scan on the resulting tree. Never leave a floating range on a package that made
it through this gate under any doubt.

## Verdict

Write one of three, with the evidence: **legítimo** (every gate passed, cite G2 and G4)
· **sospechoso** (a red flag; name it and do not install) · **no verificable** (registry
or docs unavailable; do not install, propose the alternative). "Probably fine" is not a
verdict.
