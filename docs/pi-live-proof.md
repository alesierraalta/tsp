# Pi TSP extension: live-session proof

Pinned: Pi 1.4.0 (`pi --version`), extension at `assets/hosts/pi/tsp.ts` on branch `feat/pi-extension-v2` (base `80b2812d`, main after PR #344), `tsp` built from the same tree. Harness: [assets/hosts/pi/live/](../assets/hosts/pi/live/README.md). The model is scripted, so every result below comes from Pi's real runtime and the real extension, not from a mock of either.

## What was observed

| Case | Result |
| --- | --- |
| An `edit`/`write` of non-test source produces the offer | pass |
| Answering "Sí" sends "haz el TSP" as a user message in the same session | pass |
| Answering "No" is remembered for those files; a different file is offered again | pass |
| A "No" survives resuming the stored session with `--continue` (second Pi process) | pass; the same case fails on the extension before #346 (offered twice) |
| Edits made during the TSP run itself produce no second offer | pass |
| No offer after an aborted run (`agent_settled.aborted = true`) | pass |
| No offer, and no `tsp` call at all, with `.no-testing-gate` | pass |
| No offer, and no `tsp` call at all, without a UI (`--mode json`) | pass |
| A `required` verdict (`.tsp.json` `"gate":"always"`) runs TSP without asking | pass |
| Source changed by `sed -i` through the `bash` tool produces the offer | pass (gap closed by #345; it was a known gap) |
| Source changed by another process during the turn (what a delegated worker does) produces the offer | pass (gap closed by #345) |
| A file that was already dirty before the turn and not touched by it produces no offer | pass |
| A `required` verdict in a session without a UI asks the model to run TSP | **known gap, #347** |

The remaining gap is a row of the harness with a `gap` marker: it starts failing as `GAP CLOSED` when its fix lands. The two #345 rows were gaps until the extension began reading the repository (`gitWatch`) and the markers were removed with that change.

## Events and payloads observed

- Event types reaching an RPC client: `session`, `agent_start`, `turn_start`, `message_start`/`update`/`end`, `tool_execution_start`/`update`/`end`, `turn_end`, `agent_end`, `agent_settled`, `extension_ui_request`, `response`.
- `agent_settled` carries `{ type, aborted }`. `aborted` is `true` after an `abort` command.
- The offer is `extension_ui_request` with `method: "select"`, `id`, `title` (`"¿Quieres hacer TSP?"` followed by the debt line) and `options` (`["Sí","No"]`). Other methods seen: `notify` (fields `message`, `notifyType`).
- The extension raises the question from inside its `agent_settled` handler, so the RPC client receives the `select` request in the same millisecond as, and before, the `agent_settled` event; the handler stays blocked until the client answers.
- In `--mode json` the same lifecycle events fire (`before_agent_start`, `agent_before_settle`, `agent_settled`) with `hasUI = false`; the extension then calls nothing.

## The blind spot and whether an event closes it

No Pi event reports what a shell command changed: `tool_result` and `tool_execution_end` for `bash` carry the command and its output only. Delegated workers run as separate `pi --mode rpc` processes, the extension disables itself there, and the parent sees only the subagent tool result. Edits made inside a `codemode` script do reach `tool_result` as nested `edit` calls, so that route is not a gap.

The supported way to close it is not an event but a read: at `agent_settled`, compare the repository with a snapshot taken at `before_agent_start` and let `tsp check --json --paths ... --since <head>` answer. The extension does this since #345 (`gitWatch`), and the live harness shows the offer for a `sed -i` and for a write by another process. `tsp check --json` without `--paths` already reports a `sed -i` change, and `--since <commit>` reports a unit already committed.

## Limits of this proof

- The model is scripted. It proves the seam between Pi's runtime and the extension, not how a real model behaves when the offer is accepted (it does not load the skill).
- The delegated-worker case is modelled as a write by another process; the real subagent runner was not started.
- RPC mode has `hasUI = true`; the fullscreen TUI rendering of the question and of status text was not observed.
- A harness that leaves stdin open makes `pi -p` wait for it until it is killed; the harness runs JSON mode with `stdin` ignored.
