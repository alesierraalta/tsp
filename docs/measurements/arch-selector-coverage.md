# Architecture selector coverage (#534)

## Metric and acceptance rule

The primary metric is the exit classification of `tsp probe arch --base <fixture-base> --json`. An unmatched selector must change from 0 (clean) to 2 (unmeasurable) and the diagnostic must name both the layer and the selector. Outputs and exit codes for the other three controls must stay byte-for-byte identical before and after. No merge gate was added.

## Paired reading

Baseline: `d830cccf60ad4ce7e5a90f2bdfe355066c4eadfe`. Candidate: the #534 worktree on the same base, with the selector validation diff. Both binaries were built with `make build` using Go 1.26.8 on the same Linux machine; neither arm uses a model. The four fixtures were successive commits in one temporary repository extracted from the baseline and shared by both binaries. Both sides ran twice per fixture with the same flags and paths.

| Fixture delta from the temporary baseline | Baseline | Candidate |
| --- | --- | --- |
| README change only | 2, 2 | 2, 2 |
| Measurable Go change with no forbidden edge | 0, 0 | 0, 0 |
| Added `analyzers → gate` import with the valid declaration | 1, 1 | 1, 1 |
| Same import, but the destination selector names a nonexistent package | 0, 0 | 2, 2 |

The candidate reports the `gate` layer and the unmatched `github.com/alesierraalta/tsp/internal/typo-no-such-package` selector in stderr. All other exit codes, stdout and stderr stayed identical. No variation was observed between the two deterministic repeats. `TestProbeArchExitCodes` also exercises a similar package name and a document at the selector path; neither counts as the configured Go package.

The mutation measurement could not run: `tsp mutate --fail-on-survivors 1` on the dirty candidate exited 2 because Gremlins was not installed. No mutation score was measured or inferred.

## What this does not prove

The probe still reviews added import edges in declared layers. This does not verify whole-repository architecture, ownership, or JavaScript and TypeScript cycles. The file-based Go package inventory does not establish that every package builds under every target or build configuration.
