# Integration rehearsal on a real repository

Issue #551. Reading taken on 2026-12-02 with `tsp rehearse` built from this branch at `5d70078`, on this repository itself, against the open pull requests GitHub listed for `main`.

```sh
tsp rehearse --base origin/main --suite 'go build ./...' --prs --timeout 10m
```

| Combination | Verdict | Detail |
|---|---|---|
| base | clean | the change alone builds on `origin/main` |
| base+#503 | merge-conflict | merging #503 conflicts in `README.md` and `cmd/tsp/main.go` |
| base+#493 | clean | |
| base+#545 | clean | |
| pr-selection | clean | 3 of 3 open pull requests into main rehearsed |

Exit `1`, 18 seconds. The checkout stayed clean (no modified file) and no rehearsal worktree was left behind.

Reading: the change integrates with two of the three open pull requests, and whichever of it and #503 merges second will have to resolve conflicts in the two files named. Neither branch shows this alone: each builds and passes on its own. The first report printed #503's head as a commit hash; that was fixed in this branch and pinned by a test, so the conflict now names the pull request.

## Limits

The suite was `go build ./...`, chosen to keep the reading fast; it detects integrations that do not compile, not behavioural breaks the full suite would catch. One repository, one moment. The merge is git's default merge of the branch heads, not GitHub's merge queue or a squash; it does not replay required checks. Pull requests are listed with `gh`; without it the selection is reported unavailable.
