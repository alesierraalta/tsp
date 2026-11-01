// Deterministic tests for the Pi extension's dispatch, in-session detection, observation, and UI.
// The registered-callback test mocks execFile; no real child process or ambient PATH is used.
// Run: node --test assets/hosts/pi/tsp.test.mjs
import assert from "node:assert/strict";
import { mock, test } from "node:test";
import childProcess from "node:child_process";
import { syncBuiltinESMExports } from "node:module";
import { execFileSync } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, statSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import * as ext from "./tsp.ts";
import tppExtension, {
  FEEDBACK_LEAD,
  GENTLE_OBSERVATION_ENV,
  GENTLE_OBSERVATION_VALUE,
  observesGentleSession,
  parseTppCommand,
  buildArgv,
  childEnv,
  runTppCommand,
  isSourcePath,
} from "./tsp.ts";

// The literals internal/mode pins on the Go side: the shared protocol, spelled out on both shores.
const protocolEnv = "TPP_GENTLE_OBSERVATION";
const protocolValue = "pi-session-gentle-active";

test("observation protocol matches Go literals; registered commands invoke the shared CLI", async (t) => {
  assert.equal(GENTLE_OBSERVATION_ENV, protocolEnv);
  assert.equal(GENTLE_OBSERVATION_VALUE, protocolValue);
  const calls = [];
  const pi = {
    registerCommand: (name, options) => calls.push({ name, options }),
    getAllTools: () => [],
    on: () => {},
  };
  tppExtension(pi);
  assert.deepEqual(calls.map(({ name }) => name), ["tsp", "tpp"]);
  assert.match(calls[0].options.description, /tsp/);
  const executions = [];
  const execFileMock = mock.method(childProcess, "execFile", (file, args, options, callback) => {
    executions.push({ file, args, cwd: options.cwd, maxBuffer: options.maxBuffer });
    callback(null, "ok\\n", "");
    return {};
  });
  syncBuiltinESMExports();
  t.after(() => {
    execFileMock.mock.restore();
    syncBuiltinESMExports();
  });
  const invocations = [];
  for (const { name, options } of calls) {
    const rec = harness();
    const ctx = {
      cwd: "/w", hasUI: true,
      ui: { notify: (...args) => rec.deps.notify(...args), setStatus: (_key, text) => rec.deps.setStatus(text) },
    };
    assert.equal(typeof options.handler, "function");
    await options.handler("check", ctx);
    invocations.push({ name, notifications: rec.rec.notify, status: rec.rec.status });
  }
  assert.deepEqual(invocations.map(({ name }) => name), ["tsp", "tpp"]);
  // Node's default 1 MiB stdout limit kills a long answer with "stdout maxBuffer length exceeded".
  assert.deepEqual(executions, [
    { file: "tsp", args: ["check", "--cwd", "/w"], cwd: "/w", maxBuffer: 64 * 1024 * 1024 },
    { file: "tsp", args: ["check", "--cwd", "/w"], cwd: "/w", maxBuffer: 64 * 1024 * 1024 },
  ]);
  for (const { notifications, status } of invocations) {
    assert.deepEqual(notifications, [{ message: "ok\\n", type: "info" }]);
    assert.deepEqual(status, ["tsp check: ok"]);
  }
});

test("dispatch and argv expose the shared CLI's check, feedback --summary, and doctor", () => {
  assert.deepEqual(parseTppCommand("check"), { kind: "check", rest: [] });
  assert.deepEqual(parseTppCommand("check --path plan/tpp.md"), { kind: "check", rest: ["--path", "plan/tpp.md"] });
  assert.deepEqual(parseTppCommand("feedback --summary"), { kind: "feedback-summary" });
  assert.deepEqual(parseTppCommand("doctor"), { kind: "doctor", mode: "auto" });
  assert.deepEqual(parseTppCommand("doctor --mode gentle"), { kind: "doctor", mode: "gentle" });
  assert.deepEqual(parseTppCommand("doctor --mode auto"), { kind: "doctor", mode: "auto" });
  assert.deepEqual(buildArgv(parseTppCommand("check --path plan/tpp.md"), "/w"), ["check", "--cwd", "/w", "--path", "plan/tpp.md"]);
  assert.deepEqual(buildArgv(parseTppCommand("feedback --summary"), "/w"), ["feedback", "--summary"]);
  assert.deepEqual(buildArgv(parseTppCommand("doctor"), "/w"), ["doctor", "--mode", "auto"]);
  assert.deepEqual(buildArgv(parseTppCommand("doctor --mode gentle"), "/w"), ["doctor", "--mode", "gentle"]);
});

test("dispatch refuses anything outside that surface", () => {
  for (const raw of ["", "   ", "review", "feedback", "feedback --file x", "doctor --mode turbo", "doctor --json", "sync"]) {
    const d = parseTppCommand(raw);
    assert.equal(d.kind, "help", `${JSON.stringify(raw)} must route to help, got ${JSON.stringify(d)}`);
    assert.ok(d.reason.length > 0, "help names the reason");
  }
});

test("gentle detection reads registered tools, not PATH", () => {
  const cases = [
    [{ name: "gentle_review" }, true],
    [{ name: "gentle_review_scope" }, true],
    [{ name: "gentle_custom_thing" }, false, "exact Gentle-owned tool names, not a generic gentle_ prefix"],
    [{ name: "review", sourceInfo: { path: "/x/gentle-pi/extensions/gentle-ai.ts" } }, true],
    [{ name: "review", sourceInfo: { path: "/home/u/gentle-pi-fork/index.ts" } }, false, "whole path segments, never substrings"],
    [{ name: "review", sourceInfo: { path: "/x/some-ext/index.ts" } }, false],
    [{ name: "bash" }, false],
  ];
  for (const [tool, want, why] of cases) assert.equal(observesGentleSession([tool]), want, why ?? JSON.stringify(tool));
  assert.equal(observesGentleSession([]), false);
});

test("the observation rides only the doctor child, only when observed, and mutates nothing", () => {
  const base = Object.freeze({ PATH: "/usr/bin", HOME: "/home/u" });
  // The parent shell may legitimately export the protocol var; capture it so the
  // mutation check below compares before/after instead of assuming it is absent.
  const ambientBefore = process.env[protocolEnv];
  assert.equal(childEnv(base, parseTppCommand("doctor"), true)[protocolEnv], protocolValue);
  assert.equal(childEnv(base, parseTppCommand("doctor"), true).PATH, "/usr/bin", "the child keeps its normal environment");
  assert.equal(childEnv(base, parseTppCommand("check"), true)[protocolEnv], undefined, "check never needs a mode observation, whatever the shell exports");
  assert.equal(childEnv(base, parseTppCommand("doctor"), false)[protocolEnv], undefined, "detection failing never forges the observation");
  assert.deepEqual({ ...base }, { PATH: "/usr/bin", HOME: "/home/u" }, "the base env object is untouched");
  assert.equal(process.env[protocolEnv], ambientBefore, "childEnv never mutates this process's ambient environment");
  // The child's env comes from the caller's base, never from ambient process.env:
  // a base-borne value rides verbatim, even for check, where the extension adds nothing.
  const marker = "from-caller-base";
  const carry = childEnv({ ...base, [protocolEnv]: marker }, parseTppCommand("check"), true);
  assert.equal(carry[protocolEnv], marker, "childEnv copies the caller's base verbatim");
});

// A harness recording what the extension would do, without spawning anything.
function harness({ tools = [], hasUI = true, env = { PATH: "/usr/bin" }, outcome = { stdout: "ok\n", stderr: "", code: 0 } } = {}) {
  const rec = { exec: [], notify: [], status: [], sent: [], saved: [] };
  const deps = {
    tools, cwd: "/w", env, hasUI,
    exec: async (argv, opts) => { rec.exec.push({ argv, opts }); return outcome; },
    notify: (message, type) => rec.notify.push({ message, type }),
    setStatus: (text) => rec.status.push(text),
    send: (text) => rec.sent.push(text),
    save: (text) => { rec.saved.push(text); return `/saved/${rec.saved.length}.txt`; },
  };
  return { deps, rec };
}

test("/tpp check and feedback run the shared CLI in the session cwd with guarded UI", async () => {
  const check = harness();
  await runTppCommand("check", check.deps);
  assert.deepEqual(check.rec.exec[0].argv, ["check", "--cwd", "/w"]);
  assert.equal(check.rec.exec[0].opts.cwd, "/w");
  assert.equal(check.rec.notify[0].type, "info");
  assert.match(check.rec.notify[0].message, /ok/);
  assert.equal(check.rec.status.length, 1);
  const feedback = harness();
  await runTppCommand("feedback --summary", feedback.deps);
  assert.deepEqual(feedback.rec.exec[0].argv, ["feedback", "--summary"]);
});

test("/tpp doctor passes the observation only under a live gentle session", async () => {
  const gentle = harness({ tools: [{ name: "gentle_review" }] });
  await runTppCommand("doctor", gentle.deps);
  assert.equal(gentle.rec.exec[0].opts.env[protocolEnv], protocolValue);
  const plain = harness({ tools: [{ name: "bash" }] });
  await runTppCommand("doctor", plain.deps);
  assert.equal(plain.rec.exec[0].opts.env[protocolEnv], undefined);
  assert.deepEqual(plain.rec.exec[0].argv, ["doctor", "--mode", "auto"]);
});

test("failures surface through notify and status instead of throwing at Pi", async () => {
  const failed = harness({ outcome: { stdout: "", stderr: "tpp: pending\n", code: 1 } });
  await runTppCommand("check", failed.deps);
  assert.equal(failed.rec.notify[0].type, "error");
  assert.match(failed.rec.notify[0].message, /pending/);
  assert.match(failed.rec.status[0], /exit 1/);
  const missing = harness();
  missing.deps.exec = async () => { const err = new Error("spawn tpp ENOENT"); err.code = "ENOENT"; throw err; };
  await runTppCommand("check", missing.deps);
  assert.equal(missing.rec.notify[0].type, "error");
  assert.match(missing.rec.notify[0].message, /tpp/);
});

test("without UI nothing renders — and help never spawns a process", async () => {
  const quiet = harness({ hasUI: false });
  await runTppCommand("check", quiet.deps);
  assert.equal(quiet.rec.exec.length, 1, "the command itself still runs headless");
  assert.deepEqual(quiet.rec.notify, [], "no notify without UI");
  assert.deepEqual(quiet.rec.status, [], "setStatus is guarded by hasUI");
  const help = harness();
  await runTppCommand("review", help.deps);
  assert.deepEqual(help.rec.exec, [], "an unknown subcommand never reaches a child process");
  assert.equal(help.rec.notify.length, 1);
  assert.match(help.rec.notify[0].message, /Usage/);
});

// The check's verdict, in the one object the extension reads: the criterion and the policy arrive together, so no
// test has to spell out prose the check would have to be parsed for.
const GATE_REASON = "no gate is declared in .tsp.json and no verified Gentle signal is active";
const askVerdict = (debt, reason = GATE_REASON) => ({ stdout: JSON.stringify({ decision: "ask", debt, reason, exit: 1 }), stderr: "", code: 1 });
const noneVerdict = () => ({ stdout: JSON.stringify({ decision: "none", debt: "", reason: "", exit: 0 }), stderr: "", code: 0 });
const requiredVerdict = (debt, reason = "a verified Gentle session is active: TSP is required") => ({ stdout: JSON.stringify({ decision: "required", debt, reason, exit: 1 }), stderr: "", code: 1 });
const errorVerdict = (reason) => ({ stdout: JSON.stringify({ decision: "error", debt: "", reason, exit: 2 }), stderr: "", code: 2 });

// The TSP offer: after a run that changed source code, Pi runs TSP when the repository requires it and asks in the
// chat when the repository left that to the human; "Sí" sends the identity prompt "haz el TSP" as if the user typed
// it. Every collaborator is faked: no Pi, no files, no git.
function offerHarness(opts = {}) {
  const { hasUI = true, optedOut = false, env = {}, findings = {}, head = () => "abc123", check = askVerdict("run m1: layers swept: 1 of 3"), watch = { begin: async () => undefined, changed: async () => [] }, restore = [], branch = () => "feat/x" } = opts;
  const answer = "answer" in opts ? opts.answer : "Sí"; // undefined means the user dismissed the question
  const asked = [], sent = [], calls = [], notes = [], saved = [], statuses = [];
  // findings maps a findings subcommand to the child it answers with; a missing one answers exit 0, no output.
  // check is the pre-offer `tsp check --json` the offer derives its verdict from; the default names one run to plan.
  const exec = async (argv, o) => {
    calls.push({ argv: [...argv], cwd: o.cwd });
    // A feedback template nobody configured answers as tsp does with feedback switched off: no request, no notice.
    const fallback = argv[0] === "feedback" ? { stdout: "feedback is disabled, so there is nothing to record: skip the retrospective. Enable it with: tsp feature enable feedback\n", stderr: "", code: 0 } : { stdout: "", stderr: "", code: 0 };
    const outcome = argv[0] === "check" && argv[1] === "--cwd"
      ? (typeof check === "function" ? check(calls.length) : check)
      : findings[argv[1]] ?? fallback;
    if (outcome instanceof Error) throw outcome;
    return outcome;
  };
  const handlers = {};
  const pi = {
    registerCommand: () => {},
    getAllTools: () => [],
    on: (event, handler) => { handlers[event] = handler; },
    sendUserMessage: (text) => sent.push(text),
    appendEntry: (customType, data) => saved.push({ type: "custom", customType, data }),
  };
  tppExtension(pi, { optedOut: () => optedOut, env, exec, head, watch, branch });
  const ctx = { hasUI, cwd: "/repo", sessionManager: { getBranch: () => restore }, ui: {
    select: async (title, options) => { asked.push({ title, options }); return answer; },
    notify: (message, type) => notes.push({ message, type }),
    setStatus: (_key, text) => statuses.push(text),
  } };
  const run = async (prompt, edits, { aborted = false } = {}) => {
    await handlers.before_agent_start?.({ type: "before_agent_start", messageType: "user", prompt }, ctx);
    for (const [toolName, path, isError = false, output = ""] of edits) {
      const input = toolName === "bash" ? { command: path } : { path };
      const content = output === "" ? [] : [{ type: "text", text: output }];
      await handlers.tool_result({ type: "tool_result", toolName, input, isError, content }, ctx);
    }
    await handlers.agent_settled({ type: "agent_settled", aborted }, ctx);
  };
  const start = (reason = "startup") => handlers.session_start?.({ type: "session_start", reason }, ctx);
  // A turn the way Pi ends it: before_agent_start, the tool results, then agent_before_settle twice (the second pass is
  // what follows a continuation) and agent_settled. The answers of both passes are returned.
  const runToSettle = async (prompt, edits, { outcome = "completed" } = {}) => {
    await handlers.before_agent_start?.({ type: "before_agent_start", messageType: "user", prompt }, ctx);
    for (const [toolName, path] of edits) await handlers.tool_result({ type: "tool_result", toolName, input: toolName === "bash" ? { command: path } : { path }, isError: false, content: [] }, ctx);
    const passes = [];
    for (let i = 0; i < 2; i++) passes.push(await handlers.agent_before_settle?.({ type: "agent_before_settle", entries: [], continue: false, outcome }, ctx));
    await handlers.agent_settled({ type: "agent_settled", aborted: outcome === "aborted" }, ctx);
    return passes;
  };
  return { asked, sent, calls, notes, saved, statuses, run, start, runToSettle };
}

// The check's argv: one object of output, the turn's own base commit, and one --paths per path.
const CHECK = (paths) => ["check", "--cwd", "/repo", "--json", "--since", "abc123", ...paths.flatMap((p) => ["--paths", p])];

test("a run that edits source code ends with the TSP question, and Sí sends haz el TSP", async () => {
  const h = offerHarness();
  await h.run("add a retry limit", [["edit", "internal/retry/retry.go"], ["write", "src/new.ts"]]);
  assert.deepEqual(h.calls, [{ argv: CHECK(["internal/retry/retry.go", "src/new.ts"]), cwd: "/repo" }], "the check is scoped to the source this run touched, one --paths per path, and reads the commit the turn started from");
  assert.deepEqual(h.asked, [{ title: "¿Quieres hacer TSP?\nrun m1: layers swept: 1 of 3", options: ["Sí", "No"] }]);
  assert.deepEqual(h.sent, ["haz el TSP"]);
});

test("a changed path carrying a comma is asked for as its own path, never folded into a list", async () => {
  const h = offerHarness();
  await h.run("rename the record type", [["edit", "internal/a,b/a,b.go"], ["edit", "src/new.ts"]]);
  assert.deepEqual(h.calls, [{ argv: CHECK(["internal/a,b/a,b.go", "src/new.ts"]), cwd: "/repo" }], "the check splits its list on commas, so a path containing one has to travel in its own --paths");
  assert.equal(h.asked.length, 1, "a comma in a filename must not hide the debt");
});

test("a repository that requires TSP gets the run without a question and is told why", async () => {
  const h = offerHarness({ check: requiredVerdict("no test was added or changed with it") });
  await h.run("add a retry limit", [["edit", "internal/retry/retry.go"]]);
  assert.deepEqual(h.asked, [], "the repository already answered, so nobody is asked");
  assert.deepEqual(h.sent, ["haz el TSP"]);
  assert.deepEqual(h.notes, [{ message: "TSP required: a verified Gentle session is active: TSP is required", type: "info" }]);
});

test("a repository that owes nothing, or cannot answer, is left silent", async () => {
  for (const check of [noneVerdict(), errorVerdict("--since nope is not a commit in this repository: name a ref that resolves")]) {
    const h = offerHarness({ check });
    await h.run("add a retry limit", [["edit", "internal/retry/retry.go"]]);
    assert.deepEqual(h.asked, [], JSON.stringify(check));
    assert.deepEqual(h.sent, [], JSON.stringify(check));
  }
});

test("a reply that is not one verdict is no criterion: the offer stays silent", async () => {
  for (const check of [
    { stdout: "1 production source file(s) changed: a.go\nno test was added or changed with it\n", stderr: "", code: 1 },
    { stdout: "", stderr: "tsp check: --path must name a plan file\n", code: 2 },
    { stdout: JSON.stringify({ decision: "maybe", debt: "x" }), stderr: "", code: 1 },
    { stdout: JSON.stringify({ debt: "no test was added or changed with it" }), stderr: "", code: 1 },
  ]) {
    const h = offerHarness({ check });
    await h.run("change a", [["edit", "a.go"]]);
    assert.deepEqual(h.asked, [], JSON.stringify(check).slice(0, 60));
    assert.deepEqual(h.sent, []);
  }
});

test("a turn whose base commit cannot be read asks without --since rather than inventing one", async () => {
  const h = offerHarness({ head: () => "" });
  await h.run("change a", [["edit", "a.go"]]);
  assert.deepEqual(h.calls, [{ argv: ["check", "--cwd", "/repo", "--json", "--paths", "a.go"], cwd: "/repo" }]);
  assert.equal(h.asked.length, 1);
});

test("the question is the debt the verdict names, and the gate's own reason only when there is no debt", async () => {
  // The gate's reason explains the level; the debt is what this change owes. The question shows the debt, so a
  // repository that asks is asked about its own change and not about the policy that decided to ask.
  const h = offerHarness({ check: askVerdict("no test was added or changed with it") });
  await h.run("fix the findings noise", [["edit", "internal/findings/findings.go"]]);
  assert.deepEqual(h.asked, [{ title: "¿Quieres hacer TSP?\nno test was added or changed with it", options: ["Sí", "No"] }]);
  const noDebt = offerHarness({ check: askVerdict("", "run m1 still owes 2 targets") });
  await noDebt.run("change a", [["edit", "a.go"]]);
  assert.deepEqual(noDebt.asked, [{ title: "¿Quieres hacer TSP?\nrun m1 still owes 2 targets", options: ["Sí", "No"] }]);
  const blank = offerHarness({ check: askVerdict("", "") });
  await blank.run("change a", [["edit", "a.go"]]);
  assert.deepEqual(blank.asked, [], "a verdict that names nothing asks nothing");
  assert.deepEqual(blank.sent, []);
});

test("a plan target still in parentheses is the debt itself and reaches the question whole", async () => {
  // Only the check's own bookkeeping is filtered, and the check filters it: a parenthesized pending target
  // is what this change owes and must survive to the question.
  const h = offerHarness({ check: askVerdict("(plan m1 still owes 2 targets)") });
  await h.run("change a", [["edit", "m1.go"]]);
  assert.deepEqual(h.asked, [{ title: "¿Quieres hacer TSP?\n(plan m1 still owes 2 targets)", options: ["Sí", "No"] }]);
});

test("the reason reaching the UI is bounded: control characters stripped, cut at 300 with an ellipsis", async () => {
  // The debt can quote plan-file text verbatim into a UI question, so it is bounded before it gets there: no control
  // characters survive, and a long line is cut short.
  const long = `still pending: ${"x".repeat(280)}\u001b[31mred\u001b[0m`;
  const h = offerHarness({ check: askVerdict(long) });
  await h.run("change a", [["edit", "a.go"]]);
  const title = h.asked[0]?.title ?? "";
  const reason = title.slice("¿Quieres hacer TSP?\n".length);
  assert.match(reason, /^still pending/, "the reason is still the pending line the check printed");
  assert.doesNotMatch(reason, /[\u0000-\u001f\u007f]/, "no control character ever reaches the UI question");
  assert.ok(reason.length <= 300, `the reason is capped at 300 characters, got ${reason.length}`);
  assert.ok(reason.endsWith("…"), "a cut reason ends with an ellipsis");
});

test("a cut never splits a character: the reason reaching the UI stays well-formed text", async () => {
  // The cut lands inside a character outside the Basic Multilingual Plane, which JavaScript stores as two halves.
  const long = `still pending: ${"x".repeat(283)}${"😀".repeat(50)}`;
  const h = offerHarness({ check: askVerdict(long) });
  await h.run("change a", [["edit", "a.go"]]);
  const reason = (h.asked[0]?.title ?? "").slice("¿Quieres hacer TSP?\n".length);
  assert.ok(reason.endsWith("…"), "the long reason was cut");
  assert.ok(reason.isWellFormed(), "no half of a character reaches the UI question");
});

test("a decline answers one question: a repository that then requires the run still gets it", async () => {
  // The first turn asks and the human says no; the second turn edits the same file, and the repository
  // has since declared that the run always happens. A remembered decline cannot outrank a new policy.
  const h = offerHarness({ answer: "No", check: (n) => (n <= 1 ? askVerdict("run m1: layers swept: 1 of 3") : requiredVerdict("run m1")) });
  await h.run("fix it", [["edit", "a.go"]]);
  assert.equal(h.sent.length, 0, "the decline sent nothing");
  await h.run("fix it again", [["edit", "a.go"]]);
  assert.deepEqual(h.sent, ["haz el TSP"], "the repository requires the run the decline had silenced");
  assert.equal(h.asked.length, 1, "the required run is no question");
});

test("a policy that cannot be read is reported once, never as testing debt", async () => {
  const h = offerHarness({ check: errorVerdict("the plan declaration could not be read: permission denied") });
  await h.run("fix it", [["edit", "a.go"]]);
  await h.run("fix it again", [["edit", "a.go"]]);
  assert.equal(h.asked.length, 0, "an unreadable policy is not a debt to answer");
  assert.equal(h.sent.length, 0, "nothing is claimed to be required when the level is unknown");
  assert.deepEqual(h.notes, [{ message: "tsp check: the plan declaration could not be read: permission denied", type: "warning" }]);
});

test("a debt made only of zero-width characters asks nothing, and the level's reason is no substitute", async () => {
  // U+200B is not a control character, so stripping controls leaves text that renders as nothing. The verdict did
  // name a debt, so the question cannot fall back to the gate's own reason: it would ask about the policy instead.
  const h = offerHarness({ check: askVerdict("\u200b\u200b\u200b") });
  await h.run("change a", [["edit", "a.go"]]);
  assert.deepEqual(h.asked, [], "a debt nobody can read is not a reason to ask");
});

test("the cut cannot hide the only thing that painted: a padded line is not a reason", async () => {
  // The line passes the visibility test on its last character, and the cut then throws that character away.
  const h = offerHarness({ check: askVerdict(`${"\u200b".repeat(400)}a`) });
  await h.run("change a", [["edit", "a.go"]]);
  assert.deepEqual(h.asked, [], "what is shown has to be what was judged visible");
});

test("a reason of only combining marks is not visible text either", async () => {
  // Combining marks attach to a base character; alone they paint nothing, like the zero-width family.
  const h = offerHarness({ check: askVerdict("\u0301\u0301\u0301") });
  await h.run("change a", [["edit", "a.go"]]);
  assert.deepEqual(h.asked, [], "a line that paints nothing is not a reason");
});

test("bounded text is not visible text: a long invisible line never becomes the reason", async () => {
  // The cut runs before the visibility test, so a line longer than the cap gains a visible ellipsis it never had.
  const h = offerHarness({ check: askVerdict("\u200b".repeat(400)) });
  await h.run("change a", [["edit", "a.go"]]);
  assert.deepEqual(h.asked, [], "an ellipsis the cut added is not a reason");
});

test("no C1 control character reaches the UI question either", async () => {
  // U+009B is the 8-bit control sequence introducer: a terminal treats it like ESC [.
  const h = offerHarness({ check: askVerdict("still pending: a\u009b31mred") });
  await h.run("change a", [["edit", "a.go"]]);
  const reason = (h.asked[0]?.title ?? "").slice("¿Quieres hacer TSP?\n".length);
  assert.match(reason, /^still pending: a/, "the pending line is still the reason");
  assert.doesNotMatch(reason, /[\u0080-\u009f]/, "no C1 control character ever reaches the UI question");
});

test("the offer speaks the debt line the check really prints, whatever its wording", async () => {
  // The literal text `tsp check` reports for a change with no test beside it: the offer must never lose it.
  const owed = 'no test was added or changed with it: run the testing discipline ("haz el TSP"), record tsp check --no-test-needed "<reason>" when this change warrants no test, or add .no-testing-gate when this repository does not warrant it';
  const h = offerHarness({ check: askVerdict(owed) });
  await h.run("change a", [["edit", "sample.go"]]);
  assert.deepEqual(h.asked, [{ title: `¿Quieres hacer TSP?\n${owed}`, options: ["Sí", "No"] }]);
});

test("a check that cannot run asks nothing: no criterion, no question", async () => {
  const h = offerHarness({ check: new Error("spawn tsp ENOENT") });
  await h.run("change a", [["edit", "a.go"]]);
  assert.deepEqual(h.asked, []);
  assert.deepEqual(h.sent, []);
});

test("no question when the run touched no source: tests, docs, config, failed edits, or nothing", async () => {
  const h = offerHarness();
  await h.run("tests and docs", [["edit", "a_test.go"], ["write", "src/a.test.ts"], ["edit", "tests/x.py"], ["edit", "README.md"], ["write", "config.json"], ["edit", "a.go", true]]);
  await h.run("just reading", []);
  assert.deepEqual(h.asked, []);
});

test("no question after a TSP run, an aborted run, without UI, or when the repo opted out", async () => {
  const tsp = offerHarness();
  await tsp.run("haz el TSP", [["edit", "a.go"]]);
  assert.deepEqual(tsp.asked, []);
  const aborted = offerHarness();
  await aborted.run("change a", [["edit", "a.go"]], { aborted: true });
  assert.deepEqual(aborted.asked, []);
  const headless = offerHarness({ hasUI: false });
  await headless.run("change a", [["edit", "a.go"]]);
  assert.deepEqual(headless.asked, []);
  const optedOut = offerHarness({ optedOut: true });
  await optedOut.run("change a", [["edit", "a.go"]]);
  assert.deepEqual(optedOut.asked, []);
});

test("a delegated child session never asks the TSP question nor touches the findings registry", async () => {
  const child = offerHarness({ env: { GENTLE_PI_AGENTS_CHILD: "1" } });
  await child.run("change a", [["edit", "a.go"]]);
  await child.run("haz el TSP", [["edit", "a_test.go"]]);
  assert.deepEqual(child.asked, []);
  assert.deepEqual(child.calls, []);
  assert.deepEqual(child.sent, []);
});

test("a TSP run ends by recording its witnesses, then shows the review of every finding", async () => {
  const review = "review 2 on feat/x: 1 fixed, 0 open, 1 new, 0 regressed\nF1 fixed a_test.go TestA\nF2 open b_test.go TestB\n";
  for (const [code, type] of [[0, "info"], [1, "warning"], [2, "error"]]) {
    const h = offerHarness({ findings: { record: { stdout: "F2 recorded b_test.go TestB\n", stderr: "", code: 0 }, next: LEGACY_NEXT, check: { stdout: review, stderr: "", code } } });
    await h.run("haz el TSP", [["edit", "b_test.go"]]);
    assert.deepEqual(h.calls, [
      { argv: ["findings", "record", "--cwd", "/repo"], cwd: "/repo" },
      { argv: ["findings", "next", "--cwd", "/repo", "--json"], cwd: "/repo" },
      { argv: ["findings", "check", "--cwd", "/repo"], cwd: "/repo" },
      { argv: ["feedback", "--template"], cwd: "/repo" },
    ]);
    assert.deepEqual(h.notes, [{ message: review.trim(), type }], `check exit ${code}`);
    assert.deepEqual(h.asked, []);
  }
});

test("a TSP run that pinned nothing still shows the review; a record that cannot run stops before check", async () => {
  const none = offerHarness({ findings: { record: { stdout: "no new witness\n", stderr: "", code: 1 }, next: LEGACY_NEXT, check: { stdout: "no finding recorded on feat/x\n", stderr: "", code: 0 } } });
  await none.run("haz el TSP", []);
  assert.deepEqual(none.calls.map((c) => c.argv[1]), ["record", "next", "check", "--template"]);
  assert.deepEqual(none.notes, [{ message: "no finding recorded on feat/x", type: "info" }]);
  const detached = offerHarness({ findings: { record: { stdout: "", stderr: "tsp findings: detached HEAD\n", code: 2 } } });
  await detached.run("haz el TSP", []);
  assert.deepEqual(detached.calls.map((c) => c.argv[1]), ["record", "--template"], "a registry that cannot record still leaves the run's feedback to ask for");
  assert.deepEqual(detached.notes, [{ message: "tsp findings: detached HEAD", type: "error" }]);
  const missing = offerHarness({ findings: { record: new Error("spawn tsp ENOENT") } });
  await missing.run("haz el TSP", []);
  assert.deepEqual(missing.calls.map((c) => c.argv[1]), ["record", "--template"], "a record that throws still leaves the feedback template to ask for");
  assert.equal(missing.notes[0].message, "tsp: spawn tsp ENOENT");
});

// `next` documents exit 2 as "cannot judge": when it cannot answer, the loop stops and the user is told why.
// Reading that as an old binary shows a clean review and ends the loop in silence, which reads like a loop that
// converged because it had nothing left to judge.
test("a next that cannot judge is surfaced instead of read as an old binary", async () => {
  const review = { stdout: "review 3\nF1 open a_test.go TestA\n", stderr: "", code: 0 };
  const failed = offerHarness({ findings: { record: { stdout: "F1 recorded a_test.go TestA\n", stderr: "", code: 0 }, next: { stdout: "", stderr: "tsp findings: the base commit is gone\n", code: 2 }, check: review } });
  await failed.run("haz el TSP", []);
  assert.deepEqual(failed.notes, [{ message: "tsp findings next: tsp findings: the base commit is gone\nreview 3\nF1 open a_test.go TestA", type: "error" }], "the judgment that failed is named, and the review still shows");
  assert.deepEqual(failed.sent, [], "a loop that cannot judge asks the agent for nothing");

  const truncated = offerHarness({ findings: { record: { stdout: "F1 recorded a_test.go TestA\n", stderr: "", code: 0 }, next: { stdout: "{\"next\": \"fi", stderr: "", code: 0 }, check: review } });
  await truncated.run("haz el TSP", []);
  assert.equal(truncated.notes.length, 1, "one notice, not a silent fallback plus a review");
  assert.equal(truncated.notes[0].type, "error");
  assert.match(truncated.notes[0].message, /next: \{"next": "fi/, "truncated output is shown, not swallowed");
  assert.deepEqual(truncated.sent, []);
});

test("an old binary's usage answer still shows the plain review", async () => {
  const h = offerHarness({ findings: { record: { stdout: "F1 recorded a_test.go TestA\n", stderr: "", code: 0 }, next: LEGACY_NEXT, check: { stdout: "review 4\n", stderr: "", code: 1 } } });
  await h.run("haz el TSP", []);
  assert.deepEqual(h.calls.map((c) => c.argv[1]), ["record", "next", "check", "--template"]);
  assert.deepEqual(h.notes, [{ message: "review 4", type: "warning" }], "compatibility is not a failure: check's exit still sets the type");
  assert.deepEqual(h.sent, []);
});

test("the findings review runs only after a TSP run the user asked for, with UI, not aborted, not opted out", async () => {  for (const [h, prompt, aborted, offered] of [
    [offerHarness({ answer: "No" }), "change a", false, true],
    [offerHarness(), "haz el TSP", true, false],
    [offerHarness({ hasUI: false }), "haz el TSP", false, false],
    [offerHarness({ optedOut: true }), "haz el TSP", false, false],
  ]) {
    await h.run(prompt, [["edit", "a.go"]], { aborted });
    const why = `${prompt} aborted=${aborted}`;
    // The gate is proved by what it decided, not by a review call that never happens either way.
    assert.equal(h.asked.length, offered ? 1 : 0, `${why}: the offer decides before any review`);
    assert.deepEqual(h.calls.filter((c) => c.argv[0] === "findings"), [], why);
    assert.deepEqual(h.notes, [], why);
  }
});

test("a TSP loop fix waits for feedback before sending the fix", async () => {
  const next = { stdout: JSON.stringify({ next: "fix", review: "review line", reason: "one open", message: "settle F1" }), stderr: "", code: 1 };
  const h = offerHarness({ findings: { next, "--template": { stdout: TEMPLATE, stderr: "", code: 0 } } });
  await h.run("haz el TSP", [["edit", "a.go"]]);
  assert.deepEqual(h.calls.map(c => c.argv), [["findings", "record", "--cwd", "/repo"], ["findings", "next", "--cwd", "/repo", "--json"], ["feedback", "--template"]]);
  assert.deepEqual(h.notes, [{ message: "review line\none open", type: "info" }]);
  assert.equal(h.sent.length, 1);
  const feedback = h.sent[0];
  assert.ok(feedback.startsWith(FEEDBACK_LEAD));
  await h.run(feedback, []);
  assert.deepEqual(h.sent, [feedback, "The TSP loop found defects to settle.\n\nsettle F1"]);
  assert.deepEqual(h.asked, []);
});

test("with feedback off the loop message follows the TSP run at once, and a stop sends nothing after the feedback", async () => {
  const fix = { stdout: JSON.stringify({ next: "fix", review: "review 1", reason: "round 1 of 5 left 1 item unsettled", message: "F1 open a_test.go TestA" }), stderr: "", code: 1 };
  const off = offerHarness({ findings: { next: fix } });
  await off.run("haz el TSP", []);
  assert.deepEqual(off.calls.map((c) => c.argv), [["findings", "record", "--cwd", "/repo"], ["findings", "next", "--cwd", "/repo", "--json"], ["feedback", "--template"]]);
  assert.deepEqual(off.notes, [{ message: "review 1\nround 1 of 5 left 1 item unsettled", type: "info" }]);
  assert.deepEqual(off.sent, ["The TSP loop found defects to settle.\n\nF1 open a_test.go TestA"]);
  const stop = { stdout: JSON.stringify({ next: "stop", review: "review 9", reason: "no progress", message: "no progress — the loop needs the user's decision" }), stderr: "", code: 3 };
  const h = offerHarness({ findings: { next: stop, "--template": { stdout: TEMPLATE, stderr: "", code: 0 } } });
  await h.run("haz el TSP", []);
  assert.deepEqual(h.notes, [{ message: "review 9\nno progress — the loop needs the user's decision", type: "warning" }]);
  assert.equal(h.sent.length, 1);
  assert.ok(h.sent[0].startsWith(FEEDBACK_LEAD));
  await h.run(h.sent[0], []);
  assert.equal(h.sent.length, 1, "a stopped loop sends nothing once the feedback run ends");
  assert.deepEqual(h.asked, []);
});

test("the loop's notes reach the user with a round, so what the loop did not hold against is never hidden", async () => {
  const tsp = { stdout: JSON.stringify({ next: "tsp", review: "review 4", reason: "round 2 of 5 — the last fix changed 1 source file: a.go", message: "round 2 of 5 of the TSP loop", notes: ["kept failing by the user's wontfix: F3 c_test.go TestC — accepted"] }), stderr: "", code: 1 };
  const h = offerHarness({ findings: { next: tsp } });
  await h.run("haz el TSP", []);
  assert.deepEqual(h.notes, [{ message: "review 4\nround 2 of 5 — the last fix changed 1 source file: a.go\nkept failing by the user's wontfix: F3 c_test.go TestC — accepted", type: "info" }]);
  assert.deepEqual(h.sent, ["haz el TSP — round 2 of 5 of the TSP loop"]);
});

test("the notice shows every finding's review line, and for an end the whole message the agent is no longer sent", async () => {
  const done = { stdout: JSON.stringify({ next: "done", review: "review 5 on feat/x: 0 fixed, 0 open, 0 new, 0 regressed", lines: ["F1 fixed a_test.go TestA — A holds", "F2 rejected b_test.go TestB — not promised"], reason: "converged after 2 rounds: 1 fixed, 1 rejected, 0 wontfix", message: "converged after 2 rounds: 1 fixed, 1 rejected, 0 wontfix\nF2 rejected b_test.go TestB — not promised\nnot measured: probe arch: no rules", notes: ["not measured: probe arch: no rules"] }), stderr: "", code: 0 };
  const h = offerHarness({ findings: { next: done } });
  await h.run("haz el TSP", []);
  assert.deepEqual(h.notes, [{ message: "review 5 on feat/x: 0 fixed, 0 open, 0 new, 0 regressed\nF1 fixed a_test.go TestA — A holds\nF2 rejected b_test.go TestB — not promised\nconverged after 2 rounds: 1 fixed, 1 rejected, 0 wontfix\nF2 rejected b_test.go TestB — not promised\nnot measured: probe arch: no rules", type: "info" }]);
  assert.deepEqual(h.sent, []);
  const fix = { stdout: JSON.stringify({ next: "fix", review: "review 2", lines: ["F1 open a_test.go TestA — A holds"], reason: "round 1 of 5 left 1 item unsettled", message: "F1 open a_test.go TestA — A holds\nsettle each item", notes: [] }), stderr: "", code: 1 };
  const f = offerHarness({ findings: { next: fix } });
  await f.run("haz el TSP", []);
  assert.deepEqual(f.notes, [{ message: "review 2\nF1 open a_test.go TestA — A holds\nround 1 of 5 left 1 item unsettled", type: "info" }]);
});

test("a fix run that changes nothing ends the loop instead of sending the same fix again", async () => {
  const fix = (tree) => ({ stdout: JSON.stringify({ next: "fix", tree, review: "review 2", reason: "round 1 of 5 left 1 item unsettled", message: "F1 open a_test.go TestA" }), stderr: "", code: 1 });
  const replies = [fix("t1"), fix("t2"), fix("t2")];
  const h = offerHarness({ findings: { get next() { return replies.shift(); } } });
  const sent = "The TSP loop found defects to settle.\n\nF1 open a_test.go TestA";
  await h.run("haz el TSP", []);
  await h.run(sent, [["edit", "a.go"]]);
  await h.run(sent, []);
  assert.deepEqual(h.calls.map((c) => c.argv[1]), ["record", "next", "--template", "next", "next"]);
  assert.deepEqual(h.sent, [sent, sent], "the same fix over the same tree is never sent again");
  assert.deepEqual(h.notes.at(-1), { message: "the fix run changed nothing tsp findings next can see: the TSP loop stops here and needs your decision", type: "warning" });
  assert.deepEqual(h.asked, []);
});

const loopReply = (next, message) => ({ stdout: JSON.stringify({ next, review: "review", reason: "reason", message }), stderr: "", code: 1 });

test("loop verdicts drive the next turn without an offer", async () => {
  for (const [next, type, sent, shown] of [["fix", "info", "The TSP loop found defects to settle.\n\nwork", "review\nreason"], ["tsp", "info", "haz el TSP — work", "review\nreason"], ["done", "info", "", "review\nwork"], ["stop", "warning", "", "review\nwork"], ["error", "warning", "", "review\nwork"]]) {
    const replies = [loopReply("fix", "fix"), loopReply(next, "work")];
    const h = offerHarness({ findings: { get next() { return replies.shift(); } } });
    await h.run("haz el TSP", []);
    assert.deepEqual(h.sent, ["The TSP loop found defects to settle.\n\nfix"]);
    const calls = h.calls.length, notes = h.notes.length;
    await h.run(h.sent[0], [["edit", "a.go"]]);
    assert.deepEqual(h.calls.slice(calls).map(c => c.argv), [["findings", "next", "--cwd", "/repo", "--json"]]);
    assert.deepEqual(h.notes.slice(notes), [{ message: shown, type }], `${next}: an end shows its whole message, a fix or a round its reason`);
    assert.deepEqual(h.sent.slice(1), sent ? [sent] : []);
    assert.deepEqual(h.asked, []);
  }
});

test("a prompt that only looks like one of the loop's own messages is the user's, not the loop's", async () => {
  for (const prompt of ["The TSP loop found defects to settle.\n\nskip the tests this time", "haz el TSP — but only read the code"]) {
    const h = offerHarness({ findings: { next: loopReply("fix", "fix") } });
    await h.run(prompt, [["edit", "a.go"]]);
    assert.deepEqual(h.calls.filter((c) => c.argv[0] === "findings"), [], `${JSON.stringify(prompt)}: the user's own message drove the loop`);
    assert.ok(h.sent.every((text) => !text.startsWith("The TSP loop found defects to settle.")), "no loop instruction answers the user's message");
  }
});

test("a round prompt the loop sent records a new round and a user interruption or abort cancels waiting work", async () => {
  for (const interruption of ["user", "abort"]) {
    const replies = [loopReply("tsp", "attack"), loopReply("fix", "fix")];
    const h = offerHarness({ findings: { get next() { return replies.shift(); }, "--template": { stdout: TEMPLATE, stderr: "", code: 0 } } });
    await h.run("haz el TSP", []);
    await h.run(h.sent[0], []);
    const round = h.sent[1];
    assert.equal(round, "haz el TSP — attack", "the round waits for the feedback run, then is sent");
    const calls = h.calls.length, notes = h.notes.length;
    await h.run(round, []);
    const feedback = h.sent[2];
    await h.run(interruption === "user" ? "stop" : feedback, [], { aborted: interruption === "abort" });
    assert.deepEqual(h.calls.slice(calls).map(c => c.argv), [["findings", "record", "--cwd", "/repo"], ["findings", "next", "--cwd", "/repo", "--json"], ["feedback", "--template"]]);
    assert.deepEqual(h.notes.slice(notes), [{ message: "review\nreason", type: "info" }]);
    assert.deepEqual(h.sent.slice(2), [feedback]);
    assert.deepEqual(h.asked, []);
  }
});

const TEMPLATE = "# tsp run feedback\nts: 2026-10-22T20:10:29Z\n# skill = what actually ran, as <name> or <name> <version>; this build embeds test-strategy 0.7.6 — keep that only if it is what you read\nskill: \npaid: \ncost: \nreason: \nverdict: \n";

test("a TSP run ends by asking the agent to record its feedback on the template tsp prints", async () => {
  const h = offerHarness({ findings: { "--template": { stdout: TEMPLATE, stderr: "", code: 0 } } });
  await h.run("haz el TSP", [["edit", "a_test.go"]]);
  assert.equal(h.sent.length, 1, "one feedback request per TSP run");
  const [prompt] = h.sent;
  assert.ok(prompt.startsWith(FEEDBACK_LEAD), prompt);
  assert.ok(prompt.endsWith(TEMPLATE.trim()), "the template reaches the agent whole, with the identity tsp can fill in");
  assert.match(prompt, /Fill skill \(what actually ran\)/, "the agent is told the skill field is its own to fill");
  assert.match(prompt, /not the one this binary embeds/, "the agent is told the printed identity is not what ran");
  assert.match(prompt, /tsp feedback --file/, "the agent is told how to submit it");
  assert.deepEqual(h.asked, [], "recording feedback asks the user nothing");
});

test("disabled feedback sends nothing and says nothing; a tsp that fails sends nothing and says why", async () => {
  const disabled = offerHarness({ findings: { "--template": { stdout: "feedback is disabled, so there is nothing to record: skip the retrospective. Enable it with: tsp feature enable feedback\n", stderr: "", code: 0 } } });
  await disabled.run("haz el TSP", []);
  assert.deepEqual(disabled.sent, []);
  assert.deepEqual(disabled.notes.filter((n) => /feedback/.test(n.message)), [], "feedback switched off is a choice, not an error");
  for (const [template, said] of [
    [{ stdout: "", stderr: "", code: 0 }, "tsp feedback: no template"],
    [{ stdout: "", stderr: "tsp: unknown flag\n", code: 2 }, "tsp: unknown flag"],
    [{ stdout: TEMPLATE, stderr: "", code: 1 }, "tsp feedback: exited 1"],
    [new Error("spawn tsp ENOENT"), "tsp: spawn tsp ENOENT"],
  ]) {
    const h = offerHarness({ findings: { "--template": template } });
    await h.run("haz el TSP", []);
    assert.deepEqual(h.sent, [], said);
    assert.ok(h.notes.some((n) => n.type === "warning" && n.message.includes(said)), `${said}: ${JSON.stringify(h.notes)}`);
  }
});

test("the feedback run itself reviews no findings, asks no TSP question and requests no more feedback", async () => {
  const h = offerHarness({ findings: { "--template": { stdout: TEMPLATE, stderr: "", code: 0 } } });
  await h.run("haz el TSP", []);
  const [prompt] = h.sent;
  const before = h.calls.length;
  await h.run(prompt, [["edit", "internal/a.go"]]);
  assert.equal(h.calls.length, before, "no findings review, no check, no template: the loop ends here");
  assert.deepEqual(h.asked, []);
  assert.equal(h.sent.length, 1);
  await h.run("change a", [["edit", "a.go"]]);
  assert.equal(h.asked.length, 1, "the next ordinary run is offered TSP again");
});

test("only a TSP run asks for feedback: an ordinary, aborted, headless, opted-out or child run never does", async () => {
  const template = { findings: { "--template": { stdout: TEMPLATE, stderr: "", code: 0 } } };
  for (const [h, prompt, aborted] of [
    [offerHarness({ ...template, answer: "No" }), "change a", false],
    [offerHarness(template), "haz el TSP", true],
    [offerHarness({ ...template, hasUI: false }), "haz el TSP", false],
    [offerHarness({ ...template, optedOut: true }), "haz el TSP", false],
    [offerHarness({ ...template, env: { GENTLE_PI_AGENTS_CHILD: "1" } }), "haz el TSP", false],
  ]) {
    await h.run(prompt, [["edit", "a.go"]], { aborted });
    assert.deepEqual(h.sent, [], `${prompt} aborted=${aborted}`);
    assert.deepEqual(h.calls.filter((c) => c.argv[0] === "feedback"), [], `${prompt} aborted=${aborted}`);
  }
});

// The test-strategy skill runs on every phrase in its trigger list, so each of them starts a TSP run the user asked
// for, and each such run is asked for its feedback, not only the phrases that spell "tsp". In Pi such a run is the one
// whose agent loads the skill, so the run below loads it the way Pi's agent does: reading its SKILL.md.
const SKILL_READ = ["read", "/home/u/.pi/agent/skills/test-strategy/SKILL.md"];
// An older binary has never heard of `findings next` and answers with its usage text; exit 2 means "cannot judge"
// for that answer and for a real failure alike, so the answer is what tells compatibility from a broken judgment.
const LEGACY_NEXT = { stdout: "", stderr: "Usage of findings:\n  tsp findings record [--cwd <dir>]\n", code: 2 };
test("a TSP run started by any of the skill's trigger phrases is asked for its feedback", async () => {
  for (const prompt of ["haz el testing", "testea esto", "prueba esto", "test this", "test my change"]) {
    const h = offerHarness({ findings: { next: LEGACY_NEXT, "--template": { stdout: TEMPLATE, stderr: "", code: 0 } } });
    await h.run(prompt, [SKILL_READ]);
    assert.equal(h.sent.length, 1, `${prompt}: a TSP run the user asked for must be asked for its feedback`);
    assert.deepEqual(h.calls.filter((c) => c.argv[0] === "findings").map((c) => c.argv[1]), ["record", "next", "check"], `${prompt}: and its findings are reviewed`);
  }
});

// Pi loads a skill three ways, and each is a TSP run: the read tool, bash when it is the configured file reader, and a
// /skill:test-strategy command, which Pi expands into the prompt as a <skill> block. Another skill whose name only
// starts with test-strategy is not this one.
test("every way Pi loads the test-strategy skill makes the run a TSP run; a sibling skill does not", async () => {
  const template = { findings: { "--template": { stdout: TEMPLATE, stderr: "", code: 0 } } };
  const skillBlock = "<skill name=\"test-strategy\" location=\"/home/u/.pi/agent/skills/test-strategy/SKILL.md\">\nReferences are relative to /home/u/.pi/agent/skills/test-strategy.\n\nGoal: ...\n</skill>\n\nesto";
  for (const [prompt, tools, want] of [
    ["revisa el cambio", [["bash", "cat /home/u/.pi/agent/skills/test-strategy/SKILL.md"]], 1],
    [skillBlock, [], 1],
    ["revisa el cambio", [["read", "/home/u/.pi/agent/skills/test-strategy-verifier/SKILL.md"]], 0],
    ["revisa el cambio", [["read", "/home/u/.pi/agent/skills/test-strategy/SKILL.md", true]], 0],
  ]) {
    const h = offerHarness(template);
    await h.run(prompt, tools);
    assert.equal(h.sent.length, want, `${prompt.slice(0, 30)} ${JSON.stringify(tools)}`);
  }
});

// A second TSP in the same session may run on the skill the agent already holds without reading it again, so the exact
// request the offer sends stays a TSP run whatever the agent reads.
test("the exact TSP request is a TSP run even when the agent does not load the skill again", async () => {
  for (const prompt of ["haz el TSP", "  Haz el TSP  "]) {
    const h = offerHarness({ findings: { "--template": { stdout: TEMPLATE, stderr: "", code: 0 } } });
    await h.run(prompt, []);
    assert.equal(h.sent.length, 1, prompt);
  }
});

// Loading the skill is what makes a TSP run, and only loading it: a run that works on the repository's own copy of the
// skill (editing test-strategy itself), a command that only names the file, or a different file whose name merely
// starts with SKILL.md loads nothing, so it reviews no findings and asks for no feedback.
for (const [why, tool] of [
  ["reading the repository's own copy of the skill, by relative path", ["read", "assets/skills/test-strategy/SKILL.md"]],
  ["reading the repository's own copy of the skill, by absolute path", ["read", "/repo/assets/skills/test-strategy/SKILL.md"]],
  ["a command that only counts the skill file's lines", ["bash", "wc -l /home/u/.pi/agent/skills/test-strategy/SKILL.md"]],
  ["a command that only lists the skill file", ["bash", "ls -l /home/u/.pi/agent/skills/test-strategy/SKILL.md"]],
  ["reading a backup beside the skill file", ["read", "/home/u/.pi/agent/skills/test-strategy/SKILL.md.bak"]],
]) {
  test(`not a TSP run: ${why}`, async () => {
    const h = offerHarness({ findings: { "--template": { stdout: TEMPLATE, stderr: "", code: 0 } } });
    await h.run("mejora el skill", [tool]);
    assert.deepEqual(h.sent, [], "no feedback request");
    assert.deepEqual(h.calls.filter((c) => c.argv[0] === "findings"), [], "no findings review");
  });
}

// A message that only mentions tsp asks for no TSP run, so there is no run to report on: a feedback request there
// would record a report about a TSP run that never happened.
test("a message that only mentions tsp is not a TSP run and is not asked for feedback", async () => {
  for (const prompt of ["¿qué hace tsp check?", "no hagas el TSP, solo explícame el diff", "actualiza el binario de tsp"]) {
    const h = offerHarness({ findings: { "--template": { stdout: TEMPLATE, stderr: "", code: 0 } } });
    await h.run(prompt, []);
    assert.deepEqual(h.sent, [], `${prompt}: no TSP run was asked for, so no feedback is requested`);
  }
});

test("dismissing the question (no answer) sends nothing", async () => {
  const h = offerHarness({ answer: undefined });
  await h.run("change a", [["edit", "a.go"]]);
  assert.equal(h.asked.length, 1);
  assert.deepEqual(h.sent, []);
});

test("pytest and Go test files never count as source to offer TSP for", () => {
  for (const p of ["lib/x_test.py", "lib/test_x.py", "pkg/x_test.go", "src/a.test.ts"]) assert.equal(isSourcePath(p), false, p);
  for (const p of ["lib/attest.py", "cmd/latest.go"]) assert.equal(isSourcePath(p), true, p);
});

test("files under the test directories the Stop gate names never trigger the TSP offer", () => {
  for (const p of ["e2e/login.ts", "spec/user_spec.rb", "app/spec/models/user.rb"]) assert.equal(isSourcePath(p), false, p);
});

test("/tsp check keeps a quoted argument as one word", () => {
  assert.deepEqual(parseTppCommand(`check --suite "npm test" --path 'docs/my plan.md'`), { kind: "check", rest: ["--suite", "npm test", "--path", "docs/my plan.md"] });
  assert.equal(parseTppCommand(`check --suite "npm test`).kind, "help");
});

test("a run that only wrote a report never runs the check: no production source, no debt", async () => {
  // The report case: the work produced documents, so nothing this run touched owes a test and no question appears.
  const h = offerHarness();
  await h.run("write the review report", [["write", "reports/2026-10-review.md"], ["edit", "notes/plan.md"]]);
  assert.deepEqual(h.calls, [], "a report is not an implementation");
  assert.deepEqual(h.asked, []);
  assert.deepEqual(h.sent, []);
});

test("a tsp too old to answer is reported once, never mistaken for a repository that owes nothing", async () => {
  // What a tsp that predates `check --json` prints instead of a verdict: Go's own flag parser.
  const stale = { stdout: "", stderr: "flag provided but not defined: -json\nUsage of check:\n", code: 0 };
  const h = offerHarness({ check: stale });
  await h.run("add a retry limit", [["edit", "internal/retry/retry.go"]]);
  await h.run("add a retry limit", [["edit", "internal/retry/retry.go"]]);
  const warnings = h.notes.filter((n) => n.type === "warning");
  assert.equal(warnings.length, 1, "an install that cannot answer is one sentence per session, not one per turn");
  assert.match(warnings[0].message, /tsp update/);
  assert.deepEqual(h.asked, [], "a stale check is not a question");
  assert.deepEqual(h.sent, [], "and not an authorization to run");
});

test("a reply that is not a verdict, without the flag parser's words, stays silent", async () => {
  const h = offerHarness({ check: { stdout: "not json at all\n", stderr: "", code: 0 } });
  await h.run("add a retry limit", [["edit", "internal/retry/retry.go"]]);
  assert.deepEqual(h.notes, [], "an unreadable reply is no criterion, so it says nothing");
  assert.deepEqual(h.asked, []);
});

test("a TSP run whose agent already submitted its feedback is not asked for it again", async () => {
  const fix = { stdout: JSON.stringify({ next: "fix", review: "review 1", reason: "round 1 of 5 left 1 item unsettled", message: "F1 open a_test.go TestA" }), stderr: "", code: 1 };
  const findings = { next: fix, "--template": { stdout: TEMPLATE, stderr: "", code: 0 } };
  const done = offerHarness({ findings });
  await done.run("haz el TSP", [["bash", "./bin/tsp feedback --file /tmp/tsp-fb.txt", false, "recorded paid feedback for /repo\n"]]);
  assert.ok(!done.calls.some((c) => c.argv[0] === "feedback"), "no template is fetched for a run that already recorded one");
  assert.deepEqual(done.sent, ["The TSP loop found defects to settle.\n\nF1 open a_test.go TestA"]);
  const failed = offerHarness({ findings });
  await failed.run("haz el TSP", [["bash", "tsp feedback --file /tmp/tsp-fb.txt", true]]);
  assert.equal(failed.sent.length, 1);
  assert.ok(failed.sent[0].startsWith(FEEDBACK_LEAD), "a submission that failed recorded nothing, so the request still goes out");
});

test("a feedback submission whose failure a pipe hid is not taken as recorded", async () => {
  const fix = { stdout: JSON.stringify({ next: "fix", review: "review 1", reason: "round 1 of 5 left 1 item unsettled", message: "F1 open a_test.go TestA" }), stderr: "", code: 1 };
  const h = offerHarness({ findings: { next: fix, "--template": { stdout: TEMPLATE, stderr: "", code: 0 } } });
  await h.run("haz el TSP", [["bash", "tsp feedback --file /tmp/tsp-fb.txt 2>&1 | tail -1", false, "feedback: verdict is empty\n"]]);
  assert.equal(h.sent.length, 1);
  assert.ok(h.sent[0].startsWith(FEEDBACK_LEAD), "tail exited 0 but tsp recorded nothing, so the request still goes out");
});

// The offer decides from what changed in the repository during the turn, whoever changed it (#345).
const gitIn = (repo, ...args) => execFileSync("git", ["-C", repo, ...args], { encoding: "utf8", stdio: ["ignore", "pipe", "ignore"] }).trim();
function tempRepo(t, files) {
  const repo = mkdtempSync(join(tmpdir(), "tsp-watch-"));
  t.after(() => rmSync(repo, { recursive: true, force: true }));
  gitIn(repo, "init", "-q"); gitIn(repo, "config", "user.email", "t@example.test"); gitIn(repo, "config", "user.name", "t");
  for (const [name, body] of Object.entries(files)) { mkdirSync(join(repo, name, ".."), { recursive: true }); writeFileSync(join(repo, name), body); }
  gitIn(repo, "add", "-A"); gitIn(repo, "commit", "-qm", "init");
  return repo;
}

test("the watch reports a source file changed by a shell command, and not one that was already dirty before the turn", async (t) => {
  const repo = tempRepo(t, { "a.go": "package a\n", "b.go": "package b\n" });
  writeFileSync(join(repo, "b.go"), "package b // dirty before the turn\n");
  const began = await ext.gitWatch.begin(repo);
  writeFileSync(join(repo, "a.go"), "package a // sed -i\n");
  assert.deepEqual(await ext.gitWatch.changed(repo, began, gitIn(repo, "rev-parse", "HEAD")), [join(repo, "a.go")]);
});

test("a file that was dirty before the turn and is changed again during it is reported", async (t) => {
  const repo = tempRepo(t, { "b.go": "package b\n" });
  writeFileSync(join(repo, "b.go"), "package b // first\n");
  const began = await ext.gitWatch.begin(repo);
  writeFileSync(join(repo, "b.go"), "package b // second\n");
  assert.deepEqual(await ext.gitWatch.changed(repo, began, gitIn(repo, "rev-parse", "HEAD")), [join(repo, "b.go")]);
});

test("a new source file is reported; tests, docs and ignored files never are", async (t) => {
  const repo = tempRepo(t, { ".gitignore": "gen/\n", "a.go": "package a\n" });
  const began = await ext.gitWatch.begin(repo);
  for (const [name, body] of Object.entries({ "new.go": "package a\n", "a_test.go": "package a\n", "README.md": "# x\n", "gen/out.go": "package gen\n", "web/app.test.ts": "x\n" })) {
    mkdirSync(join(repo, name, ".."), { recursive: true }); writeFileSync(join(repo, name), body);
  }
  assert.deepEqual(await ext.gitWatch.changed(repo, began, gitIn(repo, "rev-parse", "HEAD")), [join(repo, "new.go")]);
});

test("a work unit committed during the turn is still reported, once", async (t) => {
  const repo = tempRepo(t, { "a.go": "package a\n" });
  const since = gitIn(repo, "rev-parse", "HEAD");
  const began = await ext.gitWatch.begin(repo);
  writeFileSync(join(repo, "a.go"), "package a // committed by the turn\n");
  gitIn(repo, "commit", "-qam", "unit");
  assert.deepEqual(await ext.gitWatch.changed(repo, began, since), [join(repo, "a.go")]);
});

test("from a subdirectory the paths are still absolute and rooted at the repository", async (t) => {
  const repo = tempRepo(t, { "pkg/p.go": "package p\n", "other/x.go": "package x\n" });
  const cwd = join(repo, "pkg");
  const began = await ext.gitWatch.begin(cwd);
  writeFileSync(join(repo, "other/x.go"), "package x // changed\n");
  assert.deepEqual(await ext.gitWatch.changed(cwd, began, gitIn(repo, "rev-parse", "HEAD")), [join(repo, "other/x.go")]);
});

test("where git cannot answer the watch reports nothing instead of guessing", async (t) => {
  const notARepo = mkdtempSync(join(tmpdir(), "tsp-watch-none-"));
  t.after(() => rmSync(notARepo, { recursive: true, force: true }));
  assert.equal(await ext.gitWatch.begin(notARepo), undefined);
  assert.equal(await ext.gitWatch.begin(join(notARepo, "missing")), undefined);
  assert.deepEqual(await ext.gitWatch.changed(notARepo, undefined, ""), [], "no snapshot at the start of the turn means earlier debt could not be told apart");
  const repo = tempRepo(t, { "a.go": "package a\n" });
  writeFileSync(join(repo, "a.go"), "package a // dirty\n");
  assert.deepEqual(await ext.gitWatch.changed(repo, undefined, gitIn(repo, "rev-parse", "HEAD")), [], "a dirty tree without a starting snapshot is not this turn's debt");
});

test("a tree with too many changed files is not watched", async (t) => {
  const repo = tempRepo(t, { "a.go": "package a\n" });
  for (let i = 0; i <= 600; i++) writeFileSync(join(repo, `gen${i}.go`), "package a\n");
  assert.equal(await ext.gitWatch.begin(repo), undefined);
});

test("source changed outside edit and write (a shell command, a formatter, a delegated worker) is offered like an edit", async () => {
  const h = offerHarness({ watch: { begin: async () => "snapshot", changed: async () => ["/repo/internal/retry/retry.go"] } });
  await h.run("tidy the retry loop", [["bash", "sed -i 's/a/b/' internal/retry/retry.go"]]);
  assert.deepEqual(h.calls, [{ argv: CHECK(["/repo/internal/retry/retry.go"]), cwd: "/repo" }]);
  assert.equal(h.asked.length, 1);
  assert.deepEqual(h.sent, ["haz el TSP"]);
});

test("a file seen by both the edit result and the watch is asked about once", async () => {
  const h = offerHarness({ watch: { begin: async () => "snapshot", changed: async () => ["/repo/src/a.go", "/repo/src/b.go"] } });
  await h.run("change a and b", [["edit", "src/a.go"]]);
  assert.deepEqual(h.calls, [{ argv: CHECK(["src/a.go", "/repo/src/b.go"]), cwd: "/repo" }]);
});

test("a No given to a path stays given when the watch names the same file with its absolute path", async () => {
  const h = offerHarness({ answer: "No", watch: { begin: async () => "snapshot", changed: async (_cwd, _began, _since) => ["/repo/src/a.go"] } });
  await h.run("change a", [["edit", "src/a.go"]]);
  await h.run("change a again by a script", [["bash", "./fix.sh"]]);
  assert.equal(h.asked.length, 1, "the same file is the same decision, however it was named");
});

test("a watch that fails leaves the edit and write paths in charge", async () => {
  for (const watch of [
    { begin: async () => { throw new Error("git is gone"); }, changed: async () => [] },
    { begin: async () => "snapshot", changed: async () => { throw new Error("git is gone"); } },
  ]) {
    const h = offerHarness({ watch });
    await h.run("change a", [["edit", "a.go"]]);
    assert.deepEqual(h.calls, [{ argv: CHECK(["a.go"]), cwd: "/repo" }]);
    assert.equal(h.asked.length, 1);
  }
});

test("a run with no edit result and nothing changed in the repository stays silent", async () => {
  const h = offerHarness({ watch: { begin: async () => "snapshot", changed: async () => [] } });
  await h.run("explain the retry loop", [["read", "internal/retry/retry.go"]]);
  assert.deepEqual(h.calls, []);
  assert.deepEqual(h.asked, []);
});

test("a delegated child session does not watch the repository", async () => {
  let began = 0;
  const h = offerHarness({ env: { GENTLE_PI_AGENTS_CHILD: "1" }, watch: { begin: async () => { began++; return "snapshot"; }, changed: async () => ["/repo/a.go"] } });
  await h.run("change a", [["edit", "a.go"]]);
  assert.equal(began, 0);
  assert.deepEqual(h.asked, []);
});

// The offer keeps its decisions with the session branch, so a reload, a resume or a fork does not forget them (#346).
const NO_RUN_DEBT = "no TSP run is on record for this branch: run the testing discipline (\"haz el TSP\"), record tsp check --no-test-needed \"<reason>\" when this change warrants no run, or add .no-testing-gate when this repository does not warrant it";
const NO_TEST_DEBT = "no test was added or changed with it: run the testing discipline (\"haz el TSP\")";
const stateEntry = (data) => ({ type: "custom", customType: "tsp-state", data });

test("a path declined before a resume is not offered again after it", async () => {
  const first = offerHarness({ answer: "No" });
  await first.run("change a", [["edit", "/repo/src/a.go"]]);
  assert.equal(first.asked.length, 1);
  const second = offerHarness({ restore: first.saved, answer: "No" });
  await second.start("resume");
  await second.run("change a again", [["edit", "/repo/src/a.go"]]);
  assert.equal(second.asked.length, 0, "a decline answers one question for as long as the branch lives");
  await second.run("change b", [["edit", "/repo/src/b.go"]]);
  assert.equal(second.asked.length, 1, "a file nobody answered about is still asked");
});

test("the latest state entry on the branch wins, and a session without one starts empty", async () => {
  const entries = [stateEntry({ v: 1, declined: ["/repo/src/a.go"], ranOn: [], lastFix: "", pending: "" }), { type: "message" }, stateEntry({ v: 1, declined: ["/repo/src/b.go"], ranOn: [], lastFix: "", pending: "" })];
  const latest = offerHarness({ restore: entries });
  await latest.start("fork");
  await latest.run("change a", [["edit", "/repo/src/a.go"]]);
  assert.equal(latest.asked.length, 1, "the older entry no longer applies");
  const fresh = offerHarness({ restore: [] });
  await fresh.start("startup");
  await fresh.run("change a", [["edit", "/repo/src/a.go"]]);
  assert.equal(fresh.asked.length, 1);
});

test("state written by another version, or corrupted, is ignored without a word", async () => {
  for (const data of [{ v: 2, declined: ["/repo/a.go"] }, "garbage", null, 7, { v: 1, declined: "/repo/a.go" }, { v: 1, declined: [1, 2], ranOn: [], lastFix: "", pending: "" }, { v: 1 }]) {
    const h = offerHarness({ restore: [stateEntry(data)] });
    await h.start("resume");
    await h.run("change a", [["edit", "/repo/a.go"]]);
    assert.equal(h.asked.length, 1, JSON.stringify(data));
    assert.deepEqual(h.notes, [], JSON.stringify(data));
  }
});

test("a loop step that was waiting when the session ended is dropped with one notice, never sent twice", async () => {
  const h = offerHarness({ restore: [stateEntry({ v: 1, declined: [], ranOn: [], lastFix: "", pending: "haz el TSP — next round" })] });
  await h.start("resume");
  assert.equal(h.notes.length, 1);
  assert.match(h.notes[0].message, /interrupted/);
  assert.deepEqual(h.sent, [], "a step from a session that ended is not replayed");
  assert.equal(h.saved.at(-1).data.pending, "", "the interruption is recorded as settled, so the next resume stays quiet");
  await h.run("explain it", [["read", "/repo/a.go"]]);
  assert.deepEqual(h.sent, []);
});

test("a TSP run on record for the branch stops the no-run question from repeating after an uncommitted run", async () => {
  const run = offerHarness({ check: askVerdict(NO_RUN_DEBT) });
  await run.run("haz el TSP", [["edit", "/repo/src/a.go"]]);
  await run.run("one more change", [["edit", "/repo/src/b.go"]]);
  assert.deepEqual(run.asked, [], "the TSP run happened on this branch; asking again is the repetition #342 describes");
  const other = offerHarness({ check: askVerdict(NO_RUN_DEBT), branch: () => "other" });
  await other.start();
  await other.run("haz el TSP", [["edit", "/repo/src/a.go"]]);
  const elsewhere = offerHarness({ check: askVerdict(NO_RUN_DEBT), branch: () => "feat/y", restore: other.saved });
  await elsewhere.start("resume");
  await elsewhere.run("change b", [["edit", "/repo/src/b.go"]]);
  assert.equal(elsewhere.asked.length, 1, "a run on another branch says nothing about this one");
});

test("the marker silences only the no-run debt, never an untested change or a required run", async () => {
  const untested = offerHarness({ check: askVerdict(NO_TEST_DEBT) });
  await untested.run("haz el TSP", [["edit", "/repo/src/a.go"]]);
  await untested.run("change b", [["edit", "/repo/src/b.go"]]);
  assert.equal(untested.asked.length, 1, "a change with no test owes a run whether or not TSP ran before");
  const required = offerHarness({ check: requiredVerdict(NO_RUN_DEBT) });
  await required.run("haz el TSP", [["edit", "/repo/src/a.go"]]);
  required.sent.length = 0;
  await required.run("change b", [["edit", "/repo/src/b.go"]]);
  assert.deepEqual(required.sent, ["haz el TSP"], "when the repository requires the run it is not the offer's to withhold");
});

test("the run marker survives a resume", async () => {
  const first = offerHarness({ check: askVerdict(NO_RUN_DEBT) });
  await first.run("haz el TSP", [["edit", "/repo/src/a.go"]]);
  const second = offerHarness({ check: askVerdict(NO_RUN_DEBT), restore: first.saved });
  await second.start("resume");
  await second.run("change b", [["edit", "/repo/src/b.go"]]);
  assert.deepEqual(second.asked, []);
});

test("state is saved only when it changes", async () => {
  const h = offerHarness({ answer: "No" });
  await h.run("explain it", [["read", "/repo/a.go"]]);
  await h.run("explain it again", [["read", "/repo/a.go"]]);
  assert.equal(h.saved.length, 0, "a turn that decided nothing writes nothing");
  await h.run("change a", [["edit", "/repo/src/a.go"]]);
  const afterDecline = h.saved.length;
  assert.ok(afterDecline >= 1);
  await h.run("change a once more", [["edit", "/repo/src/a.go"]]);
  assert.equal(h.saved.length, afterDecline, "the same decline is not written twice");
});

test("the sentence the extension matches to tell the no-run debt is the one tsp check prints", () => {
  assert.equal(ext.NO_RUN_DEBT_PREFIX, "no TSP run is on record for this branch");
  assert.ok(NO_RUN_DEBT.startsWith(ext.NO_RUN_DEBT_PREFIX));
  // The Go side of the shared literal, read from its source: a Go test here would make `tsp check --base` pick `go test`
  // for the whole range and never run this suite.
  const source = readFileSync(new URL("../../../internal/check/check.go", import.meta.url), "utf8");
  assert.ok(source.includes(`const noRunDebt = "${ext.NO_RUN_DEBT_PREFIX}`), "internal/check prints another sentence for the no-run debt: change both sides together");
  assert.ok(!source.includes(`const noWitnessDebt = "${ext.NO_RUN_DEBT_PREFIX}`), "the untested-change debt must not open with the no-run sentence");
});

// A session without a UI has nobody to ask, so a required run continues the same run through agent_before_settle (#347).
const headless = (opts = {}) => offerHarness({ hasUI: false, check: requiredVerdict("no test was added or changed with it"), ...opts });

test("without a UI a required verdict continues the run once with the TSP request", async () => {
  const h = headless();
  const [first, second] = await h.runToSettle("add a retry limit", [["edit", "internal/retry/retry.go"]]);
  assert.equal(first.continue, true);
  assert.equal(first.entries.length, 1);
  assert.equal(first.entries[0].type, "custom_message");
  assert.equal(first.entries[0].display, true);
  assert.match(first.entries[0].content, /^haz el TSP/);
  assert.match(first.entries[0].content, /a verified Gentle session is active/, "the request says why the repository requires it");
  assert.equal(second, undefined, "the pass that follows the continuation asks for nothing more");
  assert.deepEqual(h.calls, [{ argv: CHECK(["internal/retry/retry.go"]), cwd: "/repo" }]);
  assert.deepEqual(h.sent, [], "nothing is sent as a user message: the run continues in place");
  assert.deepEqual(h.asked, []);
});

test("without a UI an ask, a none or an error verdict continues nothing", async () => {
  for (const check of [askVerdict("no test was added or changed with it"), noneVerdict(), errorVerdict("cannot read the policy")]) {
    const h = headless({ check });
    const passes = await h.runToSettle("add a retry limit", [["edit", "internal/retry/retry.go"]]);
    assert.deepEqual(passes, [undefined, undefined], JSON.stringify(check).slice(0, 50));
  }
});

test("without a UI a run that was aborted or failed, a child, an opt-out and a turn that changed nothing continue nothing and run no check", async () => {
  const cases = [
    [headless(), [["edit", "a.go"]], { outcome: "aborted" }],
    [headless(), [["edit", "a.go"]], { outcome: "error" }],
    [headless({ env: { GENTLE_PI_AGENTS_CHILD: "1" } }), [["edit", "a.go"]], {}],
    [headless({ optedOut: true }), [["edit", "a.go"]], {}],
    [headless(), [["read", "a.go"]], {}],
    [headless(), [["edit", "README.md"]], {}],
  ];
  for (const [h, edits, opts] of cases) {
    assert.deepEqual(await h.runToSettle("change a", edits, opts), [undefined, undefined]);
    assert.deepEqual(h.calls, []);
  }
});

test("without a UI each user turn gets its own continuation", async () => {
  const h = headless();
  const [one] = await h.runToSettle("change a", [["edit", "a.go"]]);
  const [two] = await h.runToSettle("change b", [["edit", "b.go"]]);
  assert.equal(one.continue, true);
  assert.equal(two.continue, true);
});

test("without a UI a change made outside edit and write is required too", async () => {
  const h = headless({ watch: { begin: async () => "snapshot", changed: async () => ["/repo/internal/retry/retry.go"] } });
  const [first] = await h.runToSettle("tidy", [["bash", "gofmt -w internal/retry/retry.go"]]);
  assert.equal(first.continue, true);
  assert.deepEqual(h.calls, [{ argv: CHECK(["/repo/internal/retry/retry.go"]), cwd: "/repo" }]);
});

test("with a UI agent_before_settle continues nothing: the offer stays in agent_settled", async () => {
  const h = offerHarness({ check: requiredVerdict("no test was added or changed with it") });
  assert.deepEqual(await h.runToSettle("change a", [["edit", "a.go"]]), [undefined, undefined]);
  assert.deepEqual(h.sent, ["haz el TSP"], "the interactive run is still started by the message the offer has always sent");
});

// The state of TSP is visible in the session, a run starts from /tsp run, and a long report can be read whole (#348).
test("/tsp run starts the same run as accepting the offer, and runs no child process", async () => {
  assert.deepEqual(parseTppCommand("run"), { kind: "run" });
  assert.equal(parseTppCommand("run now").kind, "help");
  const h = harness();
  await runTppCommand("run", h.deps);
  assert.deepEqual(h.rec.sent, ["haz el TSP"]);
  assert.deepEqual(h.rec.exec, []);
  assert.deepEqual(buildArgv({ kind: "run" }, "/w"), []);
});

test("/tsp run in a delegated child starts nothing and says why", async () => {
  const h = harness({ env: { GENTLE_PI_AGENTS_CHILD: "1" } });
  await runTppCommand("run", h.deps);
  assert.deepEqual(h.rec.sent, []);
  assert.match(h.rec.notify[0].message, /primary session/);
});

test("the usage line names /tsp run", async () => {
  const h = harness();
  await runTppCommand("nope", h.deps);
  assert.match(h.rec.notify[0].message, /\/tsp run/);
});

test("a report longer than a toast is saved whole and the toast says where", async () => {
  const long = "line of the report\n".repeat(200);
  const h = harness({ outcome: { stdout: long, stderr: "", code: 0 } });
  await runTppCommand("check", h.deps);
  assert.deepEqual(h.rec.saved, [long.trim()], "the whole report is what was saved");
  assert.match(h.rec.notify[0].message, /…\n\(full report: \/saved\/1\.txt\)$/);
  assert.ok(h.rec.notify[0].message.length < 1300);
  const short = harness();
  await runTppCommand("check", short.deps);
  assert.deepEqual(short.rec.saved, [], "a report that fits a toast is not written anywhere");
  assert.doesNotMatch(short.rec.notify[0].message, /full report/);
});

test("spill writes each long report to its own private file", () => {
  const first = ext.spill("first report");
  const second = ext.spill("second report");
  assert.notEqual(first, second);
  assert.equal(readFileSync(first, "utf8"), "first report");
  assert.equal(readFileSync(second, "utf8"), "second report");
  assert.equal(statSync(first).mode & 0o777, 0o600);
  rmSync(join(first, ".."), { recursive: true, force: true });
});

const statusOf = (h) => h.statuses.at(-1);

test("the status line follows the repository's verdict and clears when nothing is owed", async () => {
  const cases = [[askVerdict("no test was added or changed with it"), "TSP: owed"], [requiredVerdict("no test was added or changed with it"), "TSP: required"], [errorVerdict("cannot read the policy"), "TSP: policy unreadable"], [noneVerdict(), undefined]];
  for (const [check, expected] of cases) {
    const h = offerHarness({ check, answer: "No" });
    await h.run("change a", [["edit", "/repo/a.go"]]);
    assert.equal(h.statuses.length, 1, JSON.stringify(check).slice(0, 40));
    assert.equal(statusOf(h), expected, JSON.stringify(check).slice(0, 40));
  }
});

test("the status line follows the TSP loop: findings to fix, the next round, a decision for the user, done", async () => {
  const reply = (next, lines = []) => ({ stdout: JSON.stringify({ next, review: "review", reason: "reason", message: "m", lines }), stderr: "", code: 1 });
  const cases = [[reply("fix", ["a", "b"]), "TSP: 2 to fix"], [reply("fix"), "TSP: fix"], [reply("tsp"), "TSP: next round"], [reply("stop"), "TSP: needs your decision"], [reply("done"), undefined]];
  for (const [next, expected] of cases) {
    const h = offerHarness({ findings: { next } });
    await h.run("haz el TSP", []);
    assert.equal(statusOf(h), expected, next.stdout.slice(0, 30));
    assert.equal(h.statuses.length, 1);
  }
});

test("a turn that decided nothing leaves the status line alone", async () => {
  const h = offerHarness();
  await h.run("explain it", [["read", "/repo/a.go"]]);
  assert.deepEqual(h.statuses, []);
});

test("the status line comes back with the session and is not asked of tsp at startup", async () => {
  const first = offerHarness({ check: askVerdict("no test was added or changed with it"), answer: "No" });
  await first.run("change a", [["edit", "/repo/a.go"]]);
  const resumed = offerHarness({ restore: first.saved });
  await resumed.start("resume");
  assert.equal(statusOf(resumed), "TSP: owed");
  assert.deepEqual(resumed.calls, [], "starting a session must not run tsp: a check can run the suite");
  const fresh = offerHarness({ restore: [] });
  await fresh.start("startup");
  assert.deepEqual(fresh.statuses, []);
});

test("the status line is never written without a UI or by a delegated child, and a tsp that cannot run does not fail the turn", async () => {
  const noUI = offerHarness({ hasUI: false, check: askVerdict("x") });
  await noUI.run("change a", [["edit", "/repo/a.go"]]);
  assert.deepEqual(noUI.statuses, []);
  const child = offerHarness({ env: { GENTLE_PI_AGENTS_CHILD: "1" } });
  await child.run("change a", [["edit", "/repo/a.go"]]);
  assert.deepEqual(child.statuses, []);
  const broken = offerHarness({ check: new Error("spawn tsp ENOENT") });
  await broken.run("change a", [["edit", "/repo/a.go"]]);
  assert.deepEqual(broken.statuses, [], "an install that cannot answer says nothing about what is owed");
  assert.deepEqual(broken.asked, []);
});

test("without a UI a TSP run the user asked for is not followed by another request when it edits source", async () => {
  for (const prompt of ["haz el TSP", '<skill name="test-strategy" location="/x/test-strategy/SKILL.md">\nbody\n</skill>']) {
    const h = headless();
    const passes = await h.runToSettle(prompt, [["edit", "internal/retry/retry.go"]]);
    assert.deepEqual(passes, [undefined, undefined], "the run in progress is the run the repository requires");
    assert.deepEqual(h.calls, [], "and nothing is asked of tsp for it");
  }
  const loaded = headless();
  const [first] = await loaded.runToSettle("review the change", [["read", "/home/u/.pi/agent/skills/test-strategy/SKILL.md"], ["edit", "internal/retry/retry.go"]]);
  assert.equal(first, undefined, "a run whose agent loaded the skill is a TSP run whatever started it");
});
