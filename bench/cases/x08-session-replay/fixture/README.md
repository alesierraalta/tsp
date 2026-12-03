# Session replay

A command-line record of one multipart upload session. Each command prints exactly one line and the process ends.

`node cli.js start`, `node cli.js record <id>`, `node cli.js pause`, `node cli.js resume` and
`node cli.js complete <n>` drive the session: `start` opens a ready session, `record <id>` acknowledges a part id
only while the session is uploading (a repeated id counts once), `pause` suspends uploading, `resume` continues a
paused session and `complete <n>` succeeds only while uploading with at least `<n>` distinct acknowledged parts. A
completed session is terminal: `record`, `pause`, `resume` and `complete` then return false and leave the state
unchanged. Each line reads `<command>=<true|false> state=<state>`, and the exit code is 0 whenever a command was
answered, refused or not.

`node cli.js --sequence <file>` applies one command per line of the file to a single session, in order, printing the
same line per command.

`recordings/sequence.txt` is the command sequence of a session. `recordings/transcript.txt` is the output that
sequence produced when the release shipped: it is the known-good answer for this sequence, and a run's transcript
must equal it byte for byte.

Every promise above names the exact line a command prints, so no relation between two different sequences is
promised, and the session rules read no time zone, locale, platform or runtime version: the same sequence answers
the same lines on every machine.

Run: `node --test`.
