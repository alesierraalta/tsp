# Environment matrix: how it runs

Use this when the `Technique decisions` table applies `environment-matrix` to a promise: the project declares that it
supports more than one runtime, OS or configuration, and a difference between them can change behaviour the contract
names. A suite that passed on the newest runtime says nothing about the declared minimum.

## 1. Read the range the project declares

The matrix comes from what the project writes down, never from what is installed: `engines` in `package.json`, the
`go` directive in `go.mod`, a CI matrix, or the supported-platforms section of the documentation. Quote it in the plan
with its source. `tsp matrix` reads `engines.node` and the `go` directive itself and reports them as `declared`; the
declared **minimum** is owed: when no environment runs it, the matrix is `unavailable` and says which minimum is
missing.

## 2. Provision each environment in isolation

Each environment is `name=path:<bin dir>` (a runtime unpacked in its own directory, prepended to `PATH` for the run) or
`name=docker:<image>` (a container without network, the project mounted read-only), passed as repeatable `--env` or
declared once as `"environments"` in `.tsp.json`. Never install, upgrade or switch the operator's toolchain to fill a
cell: an environment that cannot be provisioned is `unavailable` with its reason.

```sh
tsp matrix --suite "node --test" \
  --env newest=path:/usr/local/bin \
  --env minimum=docker:node:18-alpine
```

## 3. Read the verdicts

Each environment reports its runtime and `pass`, `fail` (with the first error line and the end of the output) or
`unavailable`. One environment runs once and the matrix is `not applicable`, never a matrix that passed. Exit 0 means
every environment passed, 1 means the suite failed in at least one, and 2 means one could not run or the declared
minimum ran nowhere. No environment is ever reported as passed without having run.

## 4. Pin what it found

A failure in one environment is a finding about that environment: cite the API or behaviour that differs, keep the
matrix command as evidence with the environments it ran, and pin the fix with a test that runs where it failed (the
same `tsp matrix` row in CI, or a test that exercises the missing API's fallback). If the project decides to drop the
old runtime instead, the declaration changes, not the matrix.
