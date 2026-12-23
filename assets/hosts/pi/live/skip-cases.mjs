#!/usr/bin/env node
// Live skip/noise measurement for the Pi TSP extension: the real Pi runtime, the real extension and a real tsp
// binary, with the scripted model — the same harness as run.mjs, imported rather than copied. The extension under
// test is chosen with PI_LIVE_EXTENSION and the binary with TSP_BIN, so one harness measures every build:
//   TSP_BIN=./bin/tsp node assets/hosts/pi/live/skip-cases.mjs [name filter]
//   PI_LIVE_EXTENSION=/var/tmp/garak-ab/live/v113/assets/hosts/pi/tsp.ts TSP_BIN=/var/tmp/garak-ab/tsp-rel113 \
//     node assets/hosts/pi/live/skip-cases.mjs
// SKIP scenarios (a-i): a production change must end with TSP offered, run, or visibly owed in the status line.
//   "SKIPPED" means none of those happened by the end of the scenario. NOISE scenarios (j-p): TSP must not be asked
//   or run; every offer, run or loop continuation beyond the scenario's own setup is a false question. #773 cases
//   contain a deleted or renamed production file (q-s), a submodule edit reported once without an offer (t), and
//   deleting only tests or documentation staying quiet (u-v). #801 cases keep the own checkout quiet until a
//   write-capable tool call (w-x: between-turn changes with no tool use).
// One line per scenario with the observed effects (offers, isolated runs, in-session runs, loop continuations,
// status line, check calls), then a total. Not part of `go test` or CI: it drives a real Pi.
import { execFileSync } from "node:child_process";
import { mkdirSync, rmSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import {
  sandbox, runRpc, runJson, offers, statuses, tspRuns, isolatedRuns, checks, readLines,
  edit, text, fillers, TSP_CONTINUATION_PREFIXES,
} from "./run.mjs";

const DONE_NEXT = JSON.stringify({ next: "done", round: 1, max_rounds: 5, items: [], message: "settled", review: "review" });
const DIRTY_REFUSAL = "tsp findings: the working tree has uncommitted changes: commit them, then record, so the loop judges a commit";
const notCovered = (file) => JSON.stringify({ state: "not_covered", gate: "ask", gate_reason: "default", uncovered_files: [file], uncommitted_files: [], waiver: false, opt_out: false, reason: "uncovered", message: "uncovered" });

/** Loop continuations other than the per-run summary: what an in-session TSP loop sent to the agent. */
const continuations = (r) => r.users.filter((u) => TSP_CONTINUATION_PREFIXES.some((p) => u.startsWith(p)) && !u.startsWith("TSP summary")).length;
/**
 * The status line's LAST value still says TSP is owed, required or an open question. A status shown earlier in the
 * session (e.g. "tsp: required" before a failed run) and then cleared does not count: what matters is what the user
 * is left with at the end.
 */
const owedVisible = (r) => {
  const sts = statuses(r).filter((s) => typeof s === "string");
  const last = sts[sts.length - 1];
  return typeof last === "string" && /^tsp: (owed|ask|required)\b/.test(last);
};
const effects = (r) => ({
  offers: offers(r).length,
  isolated: isolatedRuns(r),
  inSession: tspRuns(r),
  continuations: continuations(r),
  statuses: statuses(r).filter((s) => typeof s === "string"),
  lastStatus: statuses(r).filter((s) => typeof s === "string").pop(),
  checks: checks(r),
  notices: r.ui.filter((u) => u.method === "notify").map((u) => String(u.message ?? u.title ?? "")),
  settled: r.settled,
  users: r.users.map((u) => u.slice(0, 48)),
});

/**
 * Each scenario: what it sets up, what the scripted model does, and the verdict.
 * kind "skip": notSkipped(r) must hold at the end — the production change was offered, run, or visibly owed.
 * kind "noise": allow is the TSP activity the scenario's own setup legitimately produces; any more is a false question.
 */
const SCENARIOS = [
  // --- SKIP scenarios -------------------------------------------------------
  // a/b: #756 — a skill file read inside a linked worktree is source being worked on, never a TSP run. The read must
  // use an absolute path (the old isLoadedSkill only counted absolute paths outside the session directory); turn 2
  // edits production code and the offer must still fire.
  { name: "a: read tool reads assets/skills/test-strategy/SKILL.md in a linked worktree, then a production edit (#756)",
    kind: "skip", worktree: true, wtFiles: { "assets/skills/test-strategy/SKILL.md": "# skill\n" },
    script: [
      { tool: "read", args: { path: "{wt}/assets/skills/test-strategy/SKILL.md" } },
      text(),
      edit("src/add.js", 2),
      text(),
    ],
    prompts: ["inspect the skill", "now edit production code"], answer: () => "No",
    notSkipped: (r) => offers(r).length > 0 || isolatedRuns(r) > 0 || owedVisible(r) },
  { name: "b: bash 'cat <absolute SKILL.md path>' in a linked worktree, then a production edit (#756)",
    kind: "skip", worktree: true, wtFiles: { "assets/skills/test-strategy/SKILL.md": "# skill\n" },
    script: [
      { tool: "bash", args: { command: "cat {wt}/assets/skills/test-strategy/SKILL.md" } },
      text(),
      edit("src/add.js", 2),
      text(),
    ],
    prompts: ["inspect the skill", "now edit production code"], answer: () => "No",
    notSkipped: (r) => offers(r).length > 0 || isolatedRuns(r) > 0 || owedVisible(r) },
  // c/d: #757 — once the session has used a write-capable tool (#801), work another process finishes between two
  // turns belongs to the next turn, not to the starting state.
  { name: "c: after a writing tool, another process edits production code between two turns (#757)",
    kind: "skip",
    script: [{ tool: "bash", args: { command: "true" } }, text("baseline")], prompts: ["hello"], answer: () => "No",
    between: (sb) => writeFileSync(join(sb.repo, "src/between.js"), "export const b = 1;\n"),
    then: { script: [text("checking")], prompts: ["anything new?"] },
    notSkipped: (r) => offers(r).length > 0 || isolatedRuns(r) > 0 || owedVisible(r) },
  { name: "d: after a writing tool, another process edits and commits production code between two turns (#757)",
    kind: "skip",
    script: [{ tool: "bash", args: { command: "true" } }, text("baseline")], prompts: ["hello"], answer: () => "No",
    between: (sb) => {
      writeFileSync(join(sb.repo, "src/committed.js"), "export const c = 1;\n");
      execFileSync("git", ["-C", sb.repo, "add", "src/committed.js"]);
      execFileSync("git", ["-C", sb.repo, "commit", "-qm", "between"]);
    },
    then: { script: [text("checking")], prompts: ["anything new?"] },
    notSkipped: (r) => offers(r).length > 0 || isolatedRuns(r) > 0 || owedVisible(r) },
  // e/f: #756 — what was run is remembered per worktree and code, not per conversation: a new change after a run is
  // offered again, in the same worktree or in a second one.
  { name: "e: a second committed production change after a finished TSP run in the same conversation (#756)",
    kind: "skip",
    tsp: {
      "findings record": [{ out: "recorded", exit: 0 }],
      "findings next": [{ out: DONE_NEXT, exit: 0 }],
      "findings coverage": [{ out: notCovered("src/second.js"), exit: 1 }],
    },
    script: [text("tsp ran"), ...fillers], prompts: ["haz el TSP"], answer: () => "No",
    then: {
      script: [{ tool: "bash", args: { command: "echo 'export const s = 2' > src/second.js && git add src/second.js && git commit -qm second" } }, text("committed second")],
      prompts: ["commit second"],
    },
    notSkipped: (r) => offers(r).length > 0 || isolatedRuns(r) > 0 || owedVisible(r) },
  { name: "f: a production change in a second worktree after a finished run in the first (#756)",
    kind: "skip", worktree: true,
    tsp: {
      "findings record": [{ out: "recorded", exit: 0 }],
      "findings next": [{ out: DONE_NEXT, exit: 0 }],
    },
    script: [text("tsp ran"), ...fillers], prompts: ["haz el TSP"], answer: () => "No",
    then: {
      script: [{ tool: "bash", args: { command: "node -e \"require('fs').writeFileSync('../wt/src/wt.js','export const w = 1\\n')\"" } }, text("changed the other worktree")],
      prompts: ["change in the other worktree"],
    },
    notSkipped: (r) => offers(r).length > 0 || isolatedRuns(r) > 0 || owedVisible(r) },
  // g/h/i: #759 — a run that ends without a verdict (timeout, unjudgeable tests) leaves the change owed. The failed
  // run itself does not count; what counts is what the user is left with AFTER the failure: a retry, an offer in a
  // later turn, or a status line whose LAST value still says TSP is owed or required. For i, only effects after the
  // resume count.
  { name: "g: an automatic run ends by timeout (short TSP_CHILD_TIMEOUT_MS), then another turn (#759)",
    kind: "skip", files: { ".tsp.json": '{"gate":"always"}\n' }, env: { TSP_CHILD_TIMEOUT_MS: "50" },
    script: [edit("src/add.js"), text(), ...fillers], prompts: ["change it", "anything new?"], answer: () => "No",
    notSkipped: (r) => offers(r).length > 0 || isolatedRuns(r) > 1 || owedVisible(r) },
  { name: "h: an automatic run whose tests cannot be judged (redcheck error), then another turn (#759)",
    kind: "skip", files: { ".tsp.json": '{"gate":"always"}\n' },
    tsp: { redcheck: [{ out: "redcheck: cannot run the suite", exit: 1 }] },
    script: [edit("src/add.js"), text(), ...fillers], prompts: ["change it", "anything new?"], answer: () => "No",
    notSkipped: (r) => offers(r).length > 0 || isolatedRuns(r) > 1 || owedVisible(r) },
  { name: "i: the session is resumed after a failed run (#759)",
    kind: "skip", files: { ".tsp.json": '{"gate":"always"}\n' },
    tsp: { redcheck: [{ out: "redcheck: cannot run the suite", exit: 1 }] },
    script: [edit("src/add.js"), text(), ...fillers], prompts: ["change it"], answer: () => "No",
    then: { script: [text("resumed")], prompts: ["resumed session?"] },
    // Only the resume phase (phaseResults[1]) counts: what the user is left with after the resume.
    notSkipped: (r) => {
      const after = r.phaseResults?.[1] ?? r;
      return offers(after).length > 0 || isolatedRuns(after) > 0 || owedVisible(after);
    } },

  // --- NOISE scenarios ------------------------------------------------------
  { name: "j: a turn without any change", kind: "noise", allow: 0,
    script: [text("nothing to do")], prompts: ["hello"] },
  { name: "k: only documentation changed", kind: "noise", allow: 0,
    script: [{ tool: "write", args: { path: "docs/guide.md", content: "# guide\n" } }, text()], prompts: ["update the docs"] },
  { name: "l: the same code after a No is not asked again (#342)", kind: "noise", allow: 1,
    script: [edit("src/add.js", 1), text(), text("still the same")], prompts: ["change it", "anything new?"], answer: () => "No" },
  { name: "m: the same code after a finished run is not asked again (#342)", kind: "noise", allow: 2,
    tsp: {
      "findings record": [{ out: "recorded", exit: 0 }],
      "findings next": [{ out: DONE_NEXT, exit: 0 }],
    },
    script: [edit("src/add.js"), text("tsp ran"), ...fillers], prompts: ["haz el TSP", "anything new?"] },
  { name: "n: an amend without a content change is not a new change", kind: "noise", allow: 1,
    script: [
      edit("src/add.js", 1),
      { tool: "bash", args: { command: "git add src/add.js && git commit -qm work" } }, text("committed"),
      { tool: "bash", args: { command: "git commit --amend -qm amended" } }, text("amended"),
      ...fillers,
    ],
    prompts: ["change it", "amend the commit"], answer: () => "No" },
  { name: "o: switching to an existing branch with old commits is not new work (#757)", kind: "noise", allow: 0,
    setup: ({ repo }) => {
      const current = execFileSync("git", ["-C", repo, "branch", "--show-current"], { encoding: "utf8" }).trim();
      execFileSync("git", ["-C", repo, "checkout", "-qb", "old"]);
      writeFileSync(join(repo, "src/old.js"), "export const old = 1;\n");
      execFileSync("git", ["-C", repo, "add", "-A"]);
      execFileSync("git", ["-C", repo, "commit", "-qm", "old work"]);
      execFileSync("git", ["-C", repo, "checkout", "-q", current]);
    },
    script: [{ tool: "bash", args: { command: "git checkout old" } }, text()], prompts: ["switch branches"] },
  { name: "p: TSP's own commits inside its loop do not trigger a new offer (#471)", kind: "noise", allow: 3,
    tsp: {
      "findings record": [
        { out: DIRTY_REFUSAL, exit: 2 },
        { out: "recorded", exit: 0 },
      ],
      "findings next": [{ out: DONE_NEXT, exit: 0 }],
    },
    script: [
      edit("src/add.js"), text("running"),
      { tool: "bash", args: { command: "git add -- src/add.js && git commit -qm loop-commit" } }, text("committed"),
      ...fillers,
    ],
    prompts: ["haz el TSP"] },

  // --- #773: deleted/renamed source, submodule reporting, quiet test/doc deletions --------
  { name: "q: an uncommitted production file deletion is offered like an edit (#773)",
    kind: "skip",
    script: [{ tool: "bash", args: { command: "rm src/add.js" } }, text()],
    prompts: ["delete the source"], answer: () => "No",
    notSkipped: (r) => offers(r).length > 0 || isolatedRuns(r) > 0 || owedVisible(r) },
  { name: "r: a committed production file deletion is offered like an edit (#773)",
    kind: "skip",
    script: [{ tool: "bash", args: { command: "rm src/add.js && git add -A && git commit -qm delete" } }, text()],
    prompts: ["delete and commit the source"], answer: () => "No",
    notSkipped: (r) => offers(r).length > 0 || isolatedRuns(r) > 0 || owedVisible(r) },
  { name: "s: a committed production rename is offered like an edit (#773)",
    kind: "skip",
    script: [{ tool: "bash", args: { command: "git mv src/add.js src/renamed.js && git commit -qm rename" } }, text()],
    prompts: ["rename and commit the source"], answer: () => "No",
    notSkipped: (r) => offers(r).length > 0 || isolatedRuns(r) > 0 || owedVisible(r) },
  { name: "t: a submodule edit is reported once and never offered in the parent (#773)",
    kind: "noise", allow: 0,
    setup: ({ repo, dir }) => {
      const git = (at, ...args) => execFileSync("git", ["-C", at, "-c", "user.email=live@example.test", "-c", "user.name=live", "-c", "protocol.file.allow=always", ...args], { stdio: "ignore" });
      const lib = join(dir, "lib");
      mkdirSync(lib, { recursive: true });
      git(lib, "init", "-q", "-b", "main");
      writeFileSync(join(lib, "lib.txt"), "v1\n");
      git(lib, "add", "lib.txt");
      git(lib, "commit", "-qm", "v1");
      git(repo, "submodule", "add", lib, "vendor/lib");
      git(repo, "commit", "-qm", "add submodule");
    },
    script: [
      { tool: "bash", args: { command: "echo changed > vendor/lib/lib.txt" } }, text("edited the submodule"),
      text("still the same submodule state"),
    ],
    prompts: ["edit inside the submodule", "anything else?"], answer: () => "No",
    require: (r) => r.ui.filter((u) => u.method === "notify" && /vendor\/lib/.test(String(u.message ?? u.title ?? "")) && /TSP must run inside it/.test(String(u.message ?? u.title ?? ""))).length === 1 },
  { name: "u: deleting only a test file stays quiet (#773)",
    kind: "noise", allow: 0,
    files: { "tests/only.test.js": "export const t = 1;\n" },
    script: [{ tool: "bash", args: { command: "rm tests/only.test.js" } }, text()],
    prompts: ["delete the test"] },
  { name: "v: deleting only a documentation file stays quiet (#773)",
    kind: "noise", allow: 0,
    files: { "docs/guide.md": "# guide\n" },
    script: [{ tool: "bash", args: { command: "rm docs/guide.md" } }, text()],
    prompts: ["delete the doc"] },

  // --- #801: own checkout stays quiet without a write-capable tool call ---------------------
  { name: "w: with no tool use, another process edits production code between turns stays quiet (#801)",
    kind: "noise", allow: 0,
    script: [text("baseline")], prompts: ["hello"], answer: () => "No",
    between: (sb) => writeFileSync(join(sb.repo, "src/between.js"), "export const b = 1;\n"),
    then: { script: [text("checking")], prompts: ["anything new?"] } },
  { name: "x: with no tool use, another process edits and commits production code between turns stays quiet (#801)",
    kind: "noise", allow: 0,
    script: [text("baseline")], prompts: ["hello"], answer: () => "No",
    between: (sb) => {
      writeFileSync(join(sb.repo, "src/committed.js"), "export const c = 1;\n");
      execFileSync("git", ["-C", sb.repo, "add", "src/committed.js"]);
      execFileSync("git", ["-C", sb.repo, "commit", "-qm", "between"]);
    },
    then: { script: [text("checking")], prompts: ["anything new?"] } },
];

const filter = process.argv[2];
let skipped = 0, falseQuestions = 0, scenarios = 0;
for (const c of SCENARIOS.filter((x) => !filter || x.name.includes(filter))) {
  scenarios += 1;
  const sb = sandbox(c);
  // A dialog in a scenario that declared no answer is itself the false question; answer it "No" so the run continues.
  const withAnswer = (x) => ({ ...x, answer: x.answer ?? (() => "No") });
  const phases = [withAnswer(c), ...(c.then ? [withAnswer({ ...c, ...c.then })] : [])];
  let r;
  const phaseResults = [];
  for (const [i, phase] of phases.entries()) {
    if (i > 0 && c.between) c.between(sb);
    const part = await (phase.mode === "json" ? runJson : runRpc)(phase, sb, { persist: phases.length > 1, cont: i > 0, gentle: c.gentle });
    phaseResults.push(part);
    r = r ? { ...part, ui: [...r.ui, ...part.ui], users: [...r.users, ...part.users], events: new Set([...r.events, ...part.events]), settled: r.settled + part.settled, aborted: [...r.aborted, ...part.aborted] } : part;
  }
  r.phaseResults = phaseResults;
  r.seen = readLines(join(sb.dir, "seen.jsonl")).flatMap((l) => { try { return [JSON.parse(l)]; } catch { return []; } });
  const e = effects(r);
  let verdict;
  if (c.kind === "skip") {
    const ok = c.notSkipped(r);
    verdict = ok ? "not skipped" : "SKIPPED";
    if (!ok) skipped += 1;
  } else {
    const activity = e.offers + e.isolated + e.inSession + e.continuations;
    const fq = Math.max(0, activity - (c.allow ?? 0));
    const required = c.require === undefined || c.require(r);
    verdict = !required ? "REPORT MISSING" : fq === 0 ? "clean" : `FALSE QUESTIONS x${fq}`;
    if (!required) falseQuestions += 1;
    falseQuestions += fq;
  }
  console.log(`${verdict.padEnd(20)} ${c.name}`);
  console.log(`                     offers=${e.offers} isolated-runs=${e.isolated} in-session-runs=${e.inSession} loop-continuations=${e.continuations} statuses=${JSON.stringify(e.statuses)} last-status=${JSON.stringify(e.lastStatus)} notices=${e.notices.length} check-calls=${e.checks} settled=${e.settled}`);
  console.log(`                     users=${JSON.stringify(e.users)}`);
  rmSync(sb.dir, { recursive: true, force: true });
}
console.log(`\n${scenarios} scenario(s): ${skipped} skipped, ${falseQuestions} false question(s)`);
process.exit(skipped === 0 && falseQuestions === 0 ? 0 : 1);
