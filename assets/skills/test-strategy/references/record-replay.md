# Record and replay, differentially: how it runs

Use this when the `Technique decisions` table applies `record-replay` to a promise: real use has sent inputs nobody
wrote a test for, a previous version answered them, and the change must not alter those answers except where its
requirement says so. Tests exercise the inputs somebody thought of; a recording holds the ones real callers sent.

## 1. A declared, sanitized recording

The recording comes from a source the project declares: a capture file, fixtures exported from real traffic, an
access log turned into invocations. Point `tsp replay --recording <file>` at it, or declare it once as `"recording"` in
`.tsp.json`. A relative `--recording` or `--intended` given on the command line is read from `--cwd` when it exists there, else
from the directory the command runs in; the recording `.tsp.json` declares is always read from the project. With no source declared, the technique is `unavailable` and the run says so (exit 2); never invent a
recording from the code under test, which would replay today's behaviour against itself.

The file holds one JSON object per line: `{"name": "...", "args": [...], "stdin": "..."}`. It is **sanitized** before it
is stored: no secrets, tokens or personal data, and no real customer identifiers; replace them with stand-ins that keep
the shape the program parses.

## 2. Both versions, the same inputs

`--before` runs the previous version and `--after` the changed one; each recorded input's arguments are appended. Get
the previous version without touching the checkout: an installed release, a build from a throwaway worktree, or a copy
the project keeps. Each input runs once on each version, and the exit status, standard output and standard error are
compared.

`--normalize <regexp>` (repeatable) removes instrument noise only: timestamps, generated ids, durations. Never the
payload. A pattern that leaves no letter or digit of an answer makes that input `unavailable`, because it would hide the
difference it should expose.

## 3. Intended changes come from the requirement

`--intended <file>` names, one per line, the recorded inputs whose answers the requirement changes on purpose. Write it
from the requirement's own words before replaying, never from the differences the replay printed. Each input then gets
one verdict:

| Verdict | Meaning |
|---|---|
| `same` | both versions answered alike once declared noise is removed |
| `intended` | they differ, and the requirement names this input |
| `unrequested` | they differ, and nothing asked for it: a finding, with both answers |
| `intended-missing` | the requirement names this input, but the answer did not change |
| `unavailable` | a version could not answer, or the noise pattern hid the answer |

Exit 0 means no unrequested difference, 1 means an unrequested difference or an intended change that did not happen,
and 2 means something could not be judged.

## 4. Pin what it found

An `unrequested` difference is a finding. Pin it as an ordinary test of the changed code that asserts the previous
answer, unless the requirement owner says the new answer is right, in which case the requirement grows and the input
moves to the intended list. Record the replay command as evidence, with the recording's path and the noise patterns
used, so the comparison can be run again.
