// tsp for Pi: the shared tsp CLI as a native /tsp command, loadable without an installer:
//   pi --extension /path/to/assets/hosts/pi/tsp.ts
//
// Detection reads this session's registered tools (pi.getAllTools()), never PATH: exact
// Gentle-owned tool names or whole gentle-pi/gentle-ai source path segments. When Gentle is
// observed, the spawned `tsp doctor` child gets the process-scoped observation through
// child_process.execFile's env — no process.env mutation, no file. That observation is session
// UX evidence for mode selection, not authentication or security authority. Gentle review
// authority is never called; UI writes are guarded by ctx.hasUI.

import { execFile, execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { existsSync, mkdtempSync, readFileSync, statSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import type { ExtensionAPI, ExtensionCommandContext, ExtensionContext } from "@earendil-works/pi-coding-agent";

/** Protocol with internal/mode (Go); mode.VerifiedGentleSignal accepts only this exact pair. */
export const GENTLE_OBSERVATION_ENV = "TPP_GENTLE_OBSERVATION";
export const GENTLE_OBSERVATION_VALUE = "pi-session-gentle-active";

export interface RegisteredTool {
  name: string;
  sourceInfo?: { path?: string };
}

export type TppDispatch =
  | { kind: "check"; rest: string[] } | { kind: "feedback-summary" }
  | { kind: "doctor"; mode: "auto" | "gentle" } | { kind: "run" } | { kind: "help"; reason: string };

// The Gentle-owned tools registered by gentle-pi, by exact name — not any gentle_* prefix.
const GENTLE_TOOLS = new Set(["gentle_odd_phase", "gentle_review", "gentle_review_capture", "gentle_review_capture_group", "gentle_review_scope"]);
// Gentle-owned directories, matched as whole path segments only — never as substrings.
const GENTLE_DIRS = new Set(["gentle-pi", "gentle-ai"]);

/** True when Gentle is actually registered in this session — no PATH lookup, no version probe. */
export function observesGentleSession(tools: readonly RegisteredTool[]): boolean {
  return tools.some((t) => GENTLE_TOOLS.has(t.name) || (t.sourceInfo?.path ?? "").split(/[\\/]+/).some((s) => GENTLE_DIRS.has(s)));
}

const HELP = "Usage: /tsp check [--path <plan.md>] [--suite \"<test command>\"] [--no-test-needed \"<reason>\"] · /tsp feedback --summary · /tsp doctor [--mode auto|gentle] · /tsp run";

/** Splits arguments on whitespace, keeping a single- or double-quoted span as one word; null when a quote is left open. */
function splitArgs(raw: string): string[] | null {
  const words: string[] = [];
  let word = "", quote = "", inWord = false;
  for (const ch of raw) {
    if (quote) {
      if (ch === quote) quote = "";
      else word += ch;
    } else if (ch === '"' || ch === "'") {
      quote = ch;
      inWord = true;
    } else if (/\s/.test(ch)) {
      if (inWord) words.push(word);
      word = "";
      inWord = false;
    } else {
      word += ch;
      inWord = true;
    }
  }
  if (quote) return null;
  if (inWord) words.push(word);
  return words;
}

/** Maps the raw arguments after /tsp or its /tpp compatibility alias. */
export function parseTppCommand(rawArgs: string): TppDispatch {
  const words = splitArgs(rawArgs);
  if (words === null) return { kind: "help", reason: "unclosed quote" };
  const [head, ...rest] = words;
  switch (head) {
    case undefined: return { kind: "help", reason: "no subcommand" };
    case "check": return { kind: "check", rest };
    case "run": return rest.length === 0 ? { kind: "run" } : { kind: "help", reason: "run takes no arguments" };
    case "feedback":
      return rest.length === 1 && rest[0] === "--summary" ? { kind: "feedback-summary" } : { kind: "help", reason: "feedback supports only --summary" };
    case "doctor": {
      if (rest.length === 0) return { kind: "doctor", mode: "auto" };
      const mode = rest[1];
      return rest.length === 2 && rest[0] === "--mode" && (mode === "auto" || mode === "gentle")
        ? { kind: "doctor", mode } : { kind: "help", reason: "doctor supports only [--mode auto|gentle]" };
    }
    default: return { kind: "help", reason: `unknown subcommand "${head}"` };
  }
}

/** The shared CLI's argv for one dispatch. */
export function buildArgv(d: TppDispatch, cwd: string): string[] {
  switch (d.kind) {
    case "check": return ["check", "--cwd", cwd, ...d.rest];
    case "feedback-summary": return ["feedback", "--summary"];
    case "doctor": return ["doctor", "--mode", d.mode];
    case "run":
    case "help": return [];
  }
}

/** Child env for one tpp process: the observation rides only an observed doctor child; base is copied, never mutated. */
export function childEnv(base: Readonly<Record<string, string | undefined>>, d: TppDispatch, gentleObserved: boolean): Record<string, string | undefined> {
  const env: Record<string, string | undefined> = { ...base };
  if (gentleObserved && d.kind === "doctor") env[GENTLE_OBSERVATION_ENV] = GENTLE_OBSERVATION_VALUE;
  return env;
}

type ExecResult = { stdout: string; stderr: string; code: number };
type ExecOpts = { cwd: string; env: Record<string, string | undefined> };
export type ExecTpp = (argv: readonly string[], opts: ExecOpts) => Promise<ExecResult>;

// Node's default 1 MiB would kill a long answer with "stdout maxBuffer length exceeded"; notices truncate it anyway.
const MAX_CHILD_OUTPUT = 64 * 1024 * 1024;

/** One tpp child without a shell; a non-zero exit is data — only a binary that never started rejects. */
export function execTpp(argv: readonly string[], opts: ExecOpts): Promise<ExecResult> {
  return new Promise((resolve, reject) => {
    execFile("tsp", [...argv], { cwd: opts.cwd, env: opts.env as NodeJS.ProcessEnv, encoding: "utf8", maxBuffer: MAX_CHILD_OUTPUT }, (error, stdout, stderr) => {
      if (error && typeof (error as { code?: unknown }).code !== "number") return reject(error);
      resolve({ stdout: String(stdout), stderr: String(stderr), code: error ? Number((error as { code?: unknown }).code) : 0 });
    });
  });
}

export interface TppDeps {
  tools: readonly RegisteredTool[];
  cwd: string;
  env: Readonly<Record<string, string | undefined>>;
  hasUI: boolean;
  exec: ExecTpp;
  notify: (message: string, type?: "info" | "warning" | "error") => void;
  setStatus?: (text: string | undefined) => void; // status-bar writer; called only when hasUI
  send?: (text: string) => void; // sends a user message to the session, as /tsp run does
  save?: (text: string) => string | undefined; // keeps a report too long for a toast; defaults to a private temp file
}

const MAX_NOTICE = 1200; // a notification is a toast, not a terminal

let spillDir: string | undefined;
let spilled = 0;
/** Writes a report too long for a toast where it can be read whole: its own private file, one per report; undefined when it cannot be written. */
export function spill(text: string): string | undefined {
  try {
    spillDir ??= mkdtempSync(join(tmpdir(), "tsp-report-"));
    const file = join(spillDir, `report-${++spilled}.txt`);
    writeFileSync(file, text, { mode: 0o600 });
    return file;
  } catch {
    return undefined;
  }
}

/** The text a toast carries: all of it when it fits, else its start and where the whole report was saved. */
const notice = (text: string, save: (text: string) => string | undefined = spill): string => {
  const whole = text.trim();
  if (whole.length <= MAX_NOTICE) return whole;
  const file = save(whole);
  return `${whole.slice(0, MAX_NOTICE)}…${file === undefined ? "" : `\n(full report: ${file})`}`;
};

/** Runs one invocation; every render is guarded by hasUI so headless sessions still get the child process. */
export async function runTppCommand(rawArgs: string, deps: TppDeps): Promise<void> {
  const d = parseTppCommand(rawArgs);
  if (d.kind === "help") {
    if (deps.hasUI) deps.notify(`${d.reason}. ${HELP}`, "warning");
    return;
  }
  if (d.kind === "run") {
    // The same request accepting the offer sends. A delegated child has nobody to run it for: the primary session does.
    if (deps.env.GENTLE_PI_AGENTS_CHILD === "1") {
      if (deps.hasUI) deps.notify("tsp run starts a TSP run in the primary session, not in a delegated child", "warning");
      return;
    }
    deps.send?.(TSP_PROMPT);
    return;
  }
  const observed = observesGentleSession(deps.tools);
  const label = d.kind === "feedback-summary" ? "feedback" : d.kind;
  let outcome: ExecResult;
  try {
    outcome = await deps.exec(buildArgv(d, deps.cwd), { cwd: deps.cwd, env: childEnv(deps.env, d, observed) });
  } catch (error) {
    if (deps.hasUI) {
      deps.notify(notice(`tsp: ${error instanceof Error ? error.message : String(error)}`, deps.save), "error");
      deps.setStatus?.("tsp: failed");
    }
    return;
  }
  if (deps.hasUI) {
    const output = outcome.stdout.trim() || outcome.stderr.trim();
    const ok = outcome.code === 0;
    deps.notify(notice(output || `tsp ${label}: ${ok ? "ok" : `exited ${outcome.code}`}`, deps.save), ok ? "info" : "error");
    const suffix = observed && d.kind === "doctor" ? " · gentle session observed" : "";
    deps.setStatus?.(`tsp ${label}: ${ok ? "ok" : `exit ${outcome.code}`}${suffix}`);
  }
}

// The TSP offer. When a run ends after the agent edited source code, and the repository still owes that change
// a test, Pi runs TSP on its own when the repository says so and asks in the chat when the repository left the
// decision open; "Sí" sends "haz el TSP" as if the user typed it, which invokes the test-strategy skill. The paths come
// from two sources: the edit and write results of this session, and what changed in the repository during the turn
// (a snapshot at its start against the tree at its end), so a shell command, a formatter or a delegated worker is
// noticed too. Where git cannot answer, only the edit and write results are used. `tsp check --json` is the
// criterion and the policy: it answers for the paths this run touched AND for the commit the turn started from,
// because a turn that commits its work unit leaves a clean tree the check alone would read as nothing changed.
// Its verdict names the decision — required means the repository declared the run, ask means it left that to the
// human, none or an error means the offer stays silent and Pi never asks a question whose answer is already known.
// When a TSP run ends, the tests it left failing are recorded as findings and `tsp findings next` decides the loop:
// fix sends the agent what to settle, tsp sends the next round, done and stop end it; the user sees the review and
// the answer every time. After a fix run only `next` is asked. The agent is also asked to record its feedback on the
// template `tsp feedback --template` prints, so each run leaves a report later runs can be tuned on, unless the run
// already recorded one (a `tsp feedback --file` whose output says it was recorded), which would count it twice; the loop's
// message waits until that feedback run ends, and an aborted turn or the user's own message drops it. The feedback
// request is a run of its own: it reviews no findings, asks no TSP question and requests no more feedback.
// A delegated child session (GENTLE_PI_AGENTS_CHILD=1) has nobody to answer, so it gets none of them.
export const OFFER_QUESTION = "¿Quieres hacer TSP?";
export const OFFER_YES = "Sí";
export const OFFER_NO = "No";
export const TSP_PROMPT = "haz el TSP";
export const FEEDBACK_LEAD = "The TSP run has ended. Record honest feedback on it.";
export const FIX_LEAD = "The TSP loop found defects to settle.";
export const ROUND_LEAD = `${TSP_PROMPT} — `;

const SOURCE_EXT = /\.(go|ts|tsx|js|jsx|mjs|cjs|py|rs|java|kt|rb|php|cs|c|cc|cpp|h|hpp|swift|scala|sh)$/;
const TEST_PATH = /(^|\/)(tests?|__tests__|testdata|e2e|spec)\/|_test\.(go|py)$|\.(test|spec)\.[^/]+$|(^|\/)test_[^/]+\.py$/;

/** True for a source file the agent may have changed behaviour in; tests, docs and config are not. */
export function isSourcePath(path: string): boolean {
  const p = path.replace(/\\/g, "/");
  return SOURCE_EXT.test(p) && !TEST_PATH.test(p);
}

/**
 * A TSP run is a run whose agent loads the test-strategy skill, whatever words started it: the skill's trigger list is
 * long and a message that only mentions tsp starts none. Pi loads a skill three ways: the read tool on its SKILL.md,
 * bash when that is the configured file reader, or a /skill:test-strategy command, which arrives as a <skill> block
 * leading the prompt. The exact request the offer sends is a TSP run too, because a second TSP in the same session may
 * run on the skill the agent already holds without reading it again. Its own edits never trigger another offer.
 *
 * Only loading counts. The file must be SKILL.md itself, not a sibling that starts with its name; a copy inside the
 * working repository (a relative path, or one under the working directory outside its .pi/ folder) is source being
 * worked on, not a skill being loaded; and a bash command counts only when it reads the file, not when it names it.
 */
const SKILL_FILE = /(^|[\/\\])test-strategy[\/\\]SKILL\.md$/;
const SKILL_BLOCK = /^<skill name="test-strategy" /;
const FILE_READER = /^\s*(cat|head|tail|less|more|bat|sed)\s/;
const isTspRequest = (prompt: string | undefined): boolean =>
  SKILL_BLOCK.test(prompt ?? "") || (prompt ?? "").trim().toLowerCase() === TSP_PROMPT.toLowerCase();
/** Which of its own messages the extension last sent: only that exact text is a feedback run, a fix run or a round. */
type OwnMessage = { prompt: string; kind: "feedback" | "fix" | "round" };
const loopKind = (message: string): OwnMessage["kind"] => (message.startsWith(FIX_LEAD) ? "fix" : "round");
function isLoadedSkill(path: string, cwd: string): boolean {
  if (!SKILL_FILE.test(path)) return false;
  const p = path.replace(/\\/g, "/");
  if (!(p.startsWith("/") || p.startsWith("~") || /^[A-Za-z]:\//.test(p))) return false;
  const root = cwd.replace(/\\/g, "/").replace(/\/+$/, "");
  return !p.startsWith(`${root}/`) || p.startsWith(`${root}/.pi/`);
}
function loadsTspSkill(toolName: string, input: unknown, cwd: string): boolean {
  const { path, command } = (input ?? {}) as { path?: unknown; command?: unknown };
  if (toolName === "read") return typeof path === "string" && isLoadedSkill(path, cwd);
  if (toolName !== "bash" || typeof command !== "string" || !FILE_READER.test(command)) return false;
  return command.split(/\s+/).map((t) => t.replace(/^['"]|['"]$/g, "")).some((t) => isLoadedSkill(t, cwd));
}

// A shell command that submits a feedback report: `tsp feedback --file <path>`, through any path to the binary.
const FEEDBACK_SUBMIT = /(?:^|[\s/;&|(])tsp\s+feedback\b[^;&|\n]*\s--file(?:[\s=]|$)/;
// What `tsp feedback --file` prints once the report is stored. A pipe can hide tsp's exit status, so the command
// counts only when its output carries this line.
const FEEDBACK_RECORDED = /^recorded (?:paid|partly|ceremony|blocked) feedback for /m;

function submitsFeedback(toolName: string, input: unknown, content: unknown): boolean {
  const { command } = (input ?? {}) as { command?: unknown };
  if (toolName !== "bash" || typeof command !== "string" || !FEEDBACK_SUBMIT.test(command)) return false;
  const text = Array.isArray(content) ? content.map((c) => (c && typeof c.text === "string" ? c.text : "")).join("\n") : "";
  return FEEDBACK_RECORDED.test(text);
}

/**
 * What the check decided about the source this run touched, or undefined when it decided nothing: the offer's whole
 * criterion and policy in one object. The edit list only says the agent touched source; the check answers for those
 * paths alone, so a plan target still open from earlier work is never mistaken for a debt this run created, and it
 * reads the commit this turn started from as well, so a turn that committed its work unit is still answered for.
 * `decision` is required, ask or none; anything else — an error verdict, a reply that is not one object, a child that
 * cannot run — yields no criterion and the offer stays silent.
 * A tsp older than this extension refuses the flag itself; that is not a verdict and not silence either, so it is
 * reported as `stale` and the caller says so once instead of going quiet about an install that cannot answer.
 */
async function checkVerdict(cwd: string, env: Readonly<Record<string, string | undefined>>, exec: ExecTpp, paths: readonly string[], since: string): Promise<Verdict | "stale" | undefined> {
  let result: ExecResult;
  try {
    // One --paths per path: a file name may itself carry a comma, and the check takes the flag whole
    // rather than splitting it, so folding the list into one value would hide exactly that file.
    const argv = ["check", "--cwd", cwd, "--json", ...(since === "" ? [] : ["--since", since]), ...paths.flatMap((p) => ["--paths", p])];
    result = await exec(argv, { cwd, env: { ...env } });
  } catch {
    return undefined;
  }
  let reply: unknown;
  try {
    reply = JSON.parse(result.stdout.trim());
  } catch {
    return STALE_CHECK.test(`${result.stdout}\n${result.stderr}`) ? "stale" : undefined;
  }
  const { decision, debt, reason } = (reply ?? {}) as { decision?: unknown; debt?: unknown; reason?: unknown };
  if (decision !== DECISION_NONE && decision !== DECISION_ASK && decision !== DECISION_REQUIRED && decision !== DECISION_ERROR) return undefined;
  // A debt that was named but does not survive reading is not the same as one never named: the first asks
  // nothing, because the check did find something a human cannot read; the second falls back to the level's reason.
  const named = typeof debt === "string" && debt.trim() !== "";
  return {
    decision,
    named,
    debt: named ? reasonOf(debt) : "",
    reason: typeof reason === "string" ? reasonOf(reason) : "",
  };
}

// What a tsp that predates `check --json` prints instead of a verdict: the flag parser's own words, never a check's.
const STALE_CHECK = /flag provided but not defined|unknown flag|invalid option/i;

export interface Verdict {
  decision: typeof DECISION_NONE | typeof DECISION_ASK | typeof DECISION_REQUIRED | typeof DECISION_ERROR;
  named: boolean; // the verdict named a debt at all
  debt: string; // what this change owes, ready to show
  reason: string; // what decided the level
}
const DECISION_NONE = "none";
const DECISION_ASK = "ask";
const DECISION_REQUIRED = "required";
const DECISION_ERROR = "error";

/**
 * The reason the question shows, or an empty string when it would show nothing. The line can quote plan-file text
 * verbatim, so it is stripped of control characters and cut at MAX_REASON characters, an ellipsis marking the cut; the
 * cap sits above the longest line the check prints, so its own wording reaches the human whole and only plan text runs
 * into it. The cut counts characters, not their UTF-16 halves, so it never leaves a lone surrogate to render.
 *
 * The visibility question is asked last, on the very text that will be shown. Asking it of the line as printed lets
 * the cut delete the only character that painted, or add an ellipsis that fakes paint, and either way the question
 * would name a line nobody can read while hiding the debt printed after it.
 */
const MAX_REASON = 300;
function reasonOf(line: string): string {
  const chars = [...line.replace(/[\u0000-\u001f\u007f-\u009f]/g, "")];
  const cut = chars.length > MAX_REASON;
  const kept = (cut ? chars.slice(0, MAX_REASON - 1) : chars).join("");
  if (!paints(kept)) return "";
  return cut ? `${kept}…` : kept;
}

/**
 * Text paints when it carries a letter, a digit or punctuation. A line of controls, formatting characters or bare
 * glyph shapes renders as nothing, and listing the invisible categories to exclude always leaves one out, so the
 * question is asked the positive way. The Hangul fillers are letters that paint nothing, so they are not paint.
 */
function paints(line: string): boolean {
  return /[\p{L}\p{N}\p{P}]/u.test(line.replace(/[\u115F\u1160\u3164\uFFA0]/g, ""));
}

export interface OfferOptions {
  optedOut?: (cwd: string) => boolean; // the repo's .no-testing-gate opt-out, shared with the Stop gate
  env?: Readonly<Record<string, string | undefined>>; // defaults to process.env
  exec?: ExecTpp; // defaults to the tsp binary
  head?: (cwd: string) => string; // the commit a turn starts from; defaults to asking git
  watch?: RepoWatch; // what changed in the repository during a turn; defaults to asking git
  branch?: (cwd: string) => string; // the branch checked out; defaults to asking git
}

/** The commit this turn starts from, or "" when it cannot be read: a repository with no commit yet owes nothing. */
export function headAt(cwd: string): string {
  try {
    // Run outside the checkout and name the repository with -C: a child process is located through its
    // own working directory on Windows, so resolving git from inside a checkout would let the checkout
    // decide which git answers merely because a turn started in it.
    const out = execFileSync("git", ["-C", cwd, "rev-parse", "HEAD"], {
      cwd: tmpdir(), encoding: "utf8", stdio: ["ignore", "pipe", "ignore"], windowsHide: true,
    }).trim();
    return /^[0-9a-f]{40}$|^[0-9a-f]{64}$/.test(out) ? out : "";
  } catch {
    return "";
  }
}

/** The branch checked out at cwd, or "" when it cannot be read or HEAD is detached. */
export function branchAt(cwd: string): string {
  try {
    return execFileSync("git", ["-C", cwd, "branch", "--show-current"], { cwd: tmpdir(), encoding: "utf8", stdio: ["ignore", "pipe", "ignore"], windowsHide: true }).trim();
  } catch {
    return "";
  }
}

/**
 * The opening of the sentence `tsp check` prints for a tested change that has no TSP run on record for its branch (the
 * sentence for a change with no test opens differently). A TSP run that ended uncommitted cannot be booked, so the
 * extension remembers it itself and withholds only this question; internal/check pins the same words.
 */
export const NO_RUN_DEBT_PREFIX = "no TSP run is on record for this branch";

/** The offer's decisions, written to the session with appendEntry so they follow its branch through reload, resume and fork. */
const STATE_TYPE = "tsp-state";
const STATUS_KEY = "tsp";
const REQUIRED_TYPE = "tsp-required"; // the custom message that asks a session without a UI for the TSP run
interface SavedState { v: 1; declined: string[]; ranOn: string[]; lastFix: string; pending: string; own?: OwnMessage; status?: string }
const isStrings = (value: unknown): value is string[] => Array.isArray(value) && value.every((item) => typeof item === "string");

/** The state the newest "tsp-state" entry of the branch recorded; undefined when there is none or it is not this version's shape. */
export function savedState(entries: readonly unknown[]): SavedState | undefined {
  const entry = [...entries].reverse().find((e) => (e as { type?: unknown; customType?: unknown } | null)?.type === "custom" && (e as { customType?: unknown }).customType === STATE_TYPE);
  const data = (entry as { data?: unknown } | undefined)?.data;
  if (typeof data !== "object" || data === null) return undefined;
  const { v, declined, ranOn, lastFix, pending, own, status } = data as Record<string, unknown>;
  if (v !== 1 || !isStrings(declined) || !isStrings(ranOn) || typeof lastFix !== "string" || typeof pending !== "string") return undefined;
  const ownShape = own as Partial<OwnMessage> | undefined;
  if (own !== undefined && !(typeof ownShape?.prompt === "string" && (ownShape.kind === "feedback" || ownShape.kind === "fix" || ownShape.kind === "round"))) return undefined;
  return { v: 1, declined, ranOn, lastFix, pending, ...(ownShape ? { own: ownShape as OwnMessage } : {}), ...(typeof status === "string" && status !== "" ? { status } : {}) };
}

/** What changed in the repository since a turn began: an opaque snapshot taken at its start, and the paths that differ at its end. */
export interface RepoWatch {
  begin(cwd: string): Promise<unknown>;
  changed(cwd: string, began: unknown, since: string): Promise<string[]>;
}

const GIT_TIMEOUT_MS = 5_000;
const MAX_WATCHED_FILES = 500; // a tree this dirty cannot be told apart cheaply: the edit and write results stay in charge
const MAX_HASHED_BYTES = 256 * 1024; // a larger file is told apart by size and modification time

function runGit(cwd: string, args: string[]): Promise<string> {
  return new Promise((resolveOut, reject) => {
    // Run outside the checkout and name the repository with -C, as headAt does.
    execFile("git", ["-C", cwd, ...args], { cwd: tmpdir(), encoding: "utf8", timeout: GIT_TIMEOUT_MS, maxBuffer: MAX_CHILD_OUTPUT, windowsHide: true },
      (error, stdout) => (error ? reject(error) : resolveOut(String(stdout))));
  });
}

function fingerprint(path: string): string {
  try {
    const info = statSync(path);
    if (!info.isFile()) return "not-a-file";
    return info.size > MAX_HASHED_BYTES ? `${info.size}:${info.mtimeMs}` : createHash("sha1").update(readFileSync(path)).digest("hex");
  } catch {
    return "absent";
  }
}

interface TreeSnapshot { root: string; files: Map<string, string> }

/** The dirty files of the repository holding cwd, each with a fingerprint; undefined where git cannot answer or the tree is too dirty. */
async function snapshotTree(cwd: string): Promise<TreeSnapshot | undefined> {
  try {
    const root = (await runGit(cwd, ["rev-parse", "--show-toplevel"])).trim();
    if (root === "") return undefined;
    const status = await runGit(root, ["status", "--porcelain=v1", "-z", "--untracked-files=all", "--no-renames"]);
    const names = status.split("\0").filter((entry) => entry.length > 3).map((entry) => entry.slice(3));
    if (names.length > MAX_WATCHED_FILES) return undefined;
    return { root, files: new Map(names.map((name) => [name, fingerprint(join(root, name))])) };
  } catch {
    return undefined;
  }
}

/**
 * The real watch. A file counts as changed in the turn when it is dirty now with another fingerprint than at the start
 * (so debt left by earlier work is never attributed to this turn), or when a commit made during the turn touched it.
 * Without a snapshot from the start of the turn nothing can be told apart, so it reports nothing. Ignored files never
 * appear in git's status, and only source files (not tests, docs or config) are returned, as absolute paths.
 */
export const gitWatch: RepoWatch = {
  begin: snapshotTree,
  async changed(cwd, began, since) {
    const before = (began as TreeSnapshot | undefined)?.files;
    if (before === undefined) return [];
    const now = await snapshotTree(cwd);
    if (now === undefined) return [];
    const names = new Set<string>();
    for (const [name, print] of now.files) if (before.get(name) !== print) names.add(name);
    if (since !== "") {
      const head = (await runGit(now.root, ["rev-parse", "HEAD"])).trim();
      if (head !== since) {
        for (const name of (await runGit(now.root, ["diff", "--name-only", "-z", "--no-renames", since, head])).split("\0")) if (name !== "") names.add(name);
      }
    }
    return [...names].filter(isSourcePath).map((name) => join(now.root, name));
  },
};

type Notify = (message: string, type?: "info" | "warning" | "error") => void;
const REVIEW_TYPE = { 0: "info", 1: "warning" } as const;

/** What the loop sends the agent next ("" for nothing) and, for a fix answer, the tree and message that identify it. */
export interface LoopStep { message: string; fix: string; status?: string | null } // status: undefined leaves the status line alone, null clears it
const NO_STEP: LoopStep = { message: "", fix: "" };

/**
 * Records the TSP run's witnesses (a record that cannot run stops there), asks `tsp findings next` what the loop owes,
 * shows the user the review, the answer and its notes, and returns the step the agent is sent next. A tsp without
 * `findings next` gets today's review instead and the loop stays manual.
 */
export async function reviewFindings(cwd: string, env: Readonly<Record<string, string | undefined>>, exec: ExecTpp, notify: Notify, record = true): Promise<LoopStep> {
  const run = (sub: string, args: string[] = []) => exec(["findings", sub, "--cwd", cwd, ...args], { cwd, env: { ...env } });
  const shown = (r: ExecResult) => notice(r.stdout.trim() || r.stderr.trim() || `tsp findings: exited ${r.code}`);
  try {
    if (record) {
      const recorded = await run("record");
      if (recorded.code !== 0 && recorded.code !== 1) { notify(shown(recorded), "error"); return NO_STEP; }
    }
    const result = await run("next", ["--json"]);
    let parsed: unknown;
    try { parsed = JSON.parse(result.stdout.trim()); } catch { parsed = null; }
    const reply = parsed && !Array.isArray(parsed) && typeof parsed === "object" ? parsed as { next?: unknown; review?: unknown; reason?: unknown; message?: unknown; notes?: unknown; tree?: unknown; lines?: unknown } : null;
    if (!reply || typeof reply.next !== "string" || !["fix", "tsp", "done", "stop", "error"].includes(reply.next)) {
      // `next` documents exit 2 as "cannot judge", and a binary that predates the subcommand answers with its
      // usage text instead. Both exit 2, so the answer decides: a usage reply is compatibility and keeps the
      // plain review, while anything else is a judgment that failed, and a failed judgment must never read as
      // "the loop found nothing to do" and end the loop without a word.
      const review = await run("check");
      const shownReview = shown(review);
      if (/^usage (of findings|: tsp)/i.test(result.stderr.trim())) {
        notify(shownReview, REVIEW_TYPE[review.code as 0 | 1] ?? "error");
        return NO_STEP;
      }
      const diagnostic = [result.stderr.trim(), result.stdout.trim()].filter(Boolean).join("\n");
      const why = diagnostic === "" ? `tsp findings next: exited ${result.code} with no answer` : `tsp findings next: ${diagnostic}`;
      notify(notice(`${why}\n${shownReview}`), "error");
      return NO_STEP;
    }
    const list = (value: unknown): unknown[] => (Array.isArray(value) ? value : []);
    const message = typeof reply.message === "string" ? reply.message : "";
    // An end sends the agent nothing more, so its whole message (the rejected findings, the items the user has to
    // decide on) is shown; a fix or a round shows its reason and notes, and its message goes to the agent.
    const terminal = reply.next === "done" || reply.next === "stop" || reply.next === "error";
    const shownLines = [reply.review, ...list(reply.lines), ...(terminal ? [message] : [reply.reason, ...list(reply.notes)])];
    notify(notice(shownLines.filter((s): s is string => typeof s === "string" && s !== "").join("\n")), reply.next === "stop" || reply.next === "error" ? "warning" : "info");
    const count = list(reply.lines).length;
    const status = loopStatus(reply.next, count);
    if (reply.next === "fix") {
      const tree = typeof reply.tree === "string" ? reply.tree : "";
      return { message: `${FIX_LEAD}\n\n${message}`, fix: tree === "" ? "" : `${tree}\n${message}`, status };
    }
    return { message: reply.next === "tsp" ? `${ROUND_LEAD}${message}` : "", fix: "", status };
  } catch (error) {
    notify(notice(`tsp: ${error instanceof Error ? error.message : String(error)}`), "error");
    return NO_STEP;
  }
}

/** What the status line shows for the loop's answer; null clears it because the loop is done. */
function loopStatus(next: string, findings: number): string | null {
  switch (next) {
    case "fix": return findings > 0 ? `TSP: ${findings} to fix` : "TSP: fix";
    case "tsp": return "TSP: next round";
    case "stop": return "TSP: needs your decision";
    case "done": return null;
    default: return "TSP: findings error";
  }
}

/**
 * The feedback request for the TSP run that just ended, or "" when there is nothing to ask. The template is asked of
 * the positive way: a reply that carries the `verdict:` field is a template, so the line tsp prints while feedback is
 * disabled, an empty reply or a failing tsp never costs the agent a run. Feedback switched off is the user's choice
 * and stays quiet; any other reply that is not a template is a request that never went out, so the user is told why.
 */
export async function feedbackRequest(cwd: string, env: Readonly<Record<string, string | undefined>>, exec: ExecTpp, notify: Notify): Promise<string> {
  try {
    const result = await exec(["feedback", "--template"], { cwd, env: { ...env } });
    const template = result.stdout.trim();
    if (result.code === 0 && template.startsWith("feedback is disabled")) return "";
    if (result.code !== 0 || !/^verdict:/m.test(template)) {
      const why = result.stderr.trim() || (result.code !== 0 ? `tsp feedback: exited ${result.code}` : "tsp feedback: no template");
      notify(notice(`${why} — no feedback was requested for this TSP run`), "warning");
      return "";
    }
    return `${FEEDBACK_LEAD} Fill skill (what actually ran), paid, cost, reason and verdict below from what that run actually found and what it cost ` +
      "(paid is \"nothing\" when it found nothing), save the report to a temporary file outside the repository and submit " +
      "it with `tsp feedback --file <that file>`. The skill field names the skill and version you actually read, not the " +
      "one this binary embeds. Do not change code or tests.\n\n" + template;
  } catch (error) {
    notify(notice(`tsp: ${error instanceof Error ? error.message : String(error)} — no feedback was requested for this TSP run`), "warning");
    return "";
  }
}

function registerOffer(pi: ExtensionAPI, opts: OfferOptions): void {
  const optedOut = opts.optedOut ?? ((cwd: string) => existsSync(join(cwd, ".no-testing-gate")));
  const env = opts.env ?? process.env;
  const exec = opts.exec ?? execTpp;
  const head = opts.head ?? headAt;
  const watch = opts.watch ?? gitWatch;
  const branch = opts.branch ?? branchAt;
  const child = env.GENTLE_PI_AGENTS_CHILD === "1";
  const edited = new Set<string>(); // source paths changed in the current run
  const declined = new Set<string>(); // absolute paths the user already said No to: one file is one decision however it was named
  const ranOn = new Set<string>(); // branches where a TSP run ended in this session: its record may be missing if the run left the tree dirty
  let headlessAsked = false; // this turn already weighed a required run without a UI: one continuation at most
  let turnHead = ""; // the commit this turn started from: what --since reads the work unit against
  let began: unknown; // the repository as the turn found it: what the paths changed during the turn are measured against
  let staleNotified = false; // a tsp too old to answer is reported once, not once per turn
  let errorNotified = false; // a policy that could not be read is reported once, without becoming debt
  let tspRun = false;
  let feedbackGiven = false; // the agent already submitted this run's feedback itself, so asking again counts it twice
  let feedbackRun = false;
  let fixRun = false;
  let pending = "";
  let status: string | undefined; // what the status line shows, kept with the session so a resume shows it again
  let lastFix = ""; // the fix answer the agent was last sent: the same one again after its fix run means it changed nothing
  // A user's message that merely starts like one of the extension's own is the user's: it never runs the loop.
  let own: OwnMessage | undefined;
  // The state that outlives a runtime. A delegated child has no session of its own to keep it in.
  const snapshot = (): SavedState => ({ v: 1, declined: [...declined].sort(), ranOn: [...ranOn].sort(), lastFix, pending, ...(own ? { own } : {}), ...(status ? { status } : {}) });
  /** Sets the status line (undefined clears it). Only a session with a UI of its own has one. */
  const show = (ctx: ExtensionContext, text: string | undefined) => {
    if (!ctx.hasUI || child) return;
    status = text;
    ctx.ui.setStatus(STATUS_KEY, text);
  };
  const statusOfVerdict = (v: Verdict): string | undefined => {
    switch (v.decision) {
      case DECISION_REQUIRED: return "TSP: required";
      case DECISION_ASK: return "TSP: owed";
      case DECISION_ERROR: return "TSP: policy unreadable";
      default: return undefined;
    }
  };
  let written = JSON.stringify(snapshot());
  const persist = () => {
    if (child) return;
    const state = snapshot();
    const text = JSON.stringify(state);
    if (text === written) return;
    written = text;
    pi.appendEntry(STATE_TYPE, state);
  };
  const send = (prompt: string, kind: OwnMessage["kind"]) => {
    own = { prompt, kind };
    persist();
    pi.sendUserMessage(prompt);
  };
  pi.on("session_start", (_event, ctx) => {
    let state: SavedState | undefined;
    try { state = savedState(ctx.sessionManager.getBranch()); } catch { state = undefined; }
    declined.clear(); ranOn.clear();
    lastFix = state?.lastFix ?? ""; pending = state?.pending ?? ""; own = state?.own; status = state?.status;
    state?.declined.forEach((p) => declined.add(p));
    state?.ranOn.forEach((b) => ranOn.add(b));
    written = JSON.stringify(snapshot());
    // A step that was waiting when the session ended belongs to a conversation that is gone: replaying it would
    // start a TSP round nobody asked for today, so it is dropped and the user is told how to begin again.
    const interrupted = pending !== "";
    pending = ""; own = undefined;
    if (interrupted && ctx.hasUI && !child) ctx.ui.notify(notice(`a TSP loop step was interrupted when the session ended and was not replayed: say "${TSP_PROMPT}" to start a new round`), "warning");
    if (status && ctx.hasUI && !child) ctx.ui.setStatus(STATUS_KEY, status); // from the session, never from tsp: a check can run the suite
    persist();
  });
  pi.on("before_agent_start", async (event, ctx) => {
    edited.clear();
    headlessAsked = false;
    turnHead = head(ctx.cwd);
    const user = event.messageType === "user";
    const mine = user && own !== undefined && (event.prompt ?? "").trim() === own.prompt.trim() ? own.kind : undefined;
    if (user) { own = undefined; feedbackGiven = false; }
    feedbackRun = mine === "feedback";
    if (user && !feedbackRun) pending = "";
    fixRun = mine === "fix";
    tspRun = !feedbackRun && !fixRun && user && (mine === "round" || isTspRequest(event.prompt));
    persist();
    // Last, so the flags above are set before this waits: a delegated child has nobody to ask and never watches.
    began = child ? undefined : await watch.begin(ctx.cwd).catch(() => undefined);
  });
  pi.on("tool_result", (event, ctx) => {
    if (!feedbackRun && !fixRun && !event.isError && loadsTspSkill(event.toolName, event.input, ctx.cwd)) tspRun = true;
    if (!event.isError && submitsFeedback(event.toolName, event.input, event.content)) feedbackGiven = true;
    const path = (event.input as { path?: unknown }).path;
    if ((event.toolName === "edit" || event.toolName === "write") && !event.isError && typeof path === "string" && isSourcePath(path)) edited.add(path);
  });
  // Nobody can be asked without a UI, so a repository that requires the run gets it as a continuation of the same run;
  // an ask is the human's question and stays unasked. Once per turn: the pass that follows the continuation finds it done.
  pi.on("agent_before_settle", async (event, ctx) => {
    // A run that is already a TSP run (asked for, or its agent loaded the skill) is the run the repository requires.
    if (ctx.hasUI || child || headlessAsked || tspRun || fixRun || feedbackRun || event.outcome !== "completed" || optedOut(ctx.cwd)) return undefined;
    headlessAsked = true;
    const paths = [...edited];
    const known = new Set(paths.map((p) => resolve(ctx.cwd, p)));
    for (const path of await watch.changed(ctx.cwd, began, turnHead).catch(() => [] as string[])) {
      if (!known.has(path)) { known.add(path); paths.push(path); }
    }
    if (paths.length === 0) return undefined;
    const verdict = await checkVerdict(ctx.cwd, env, exec, paths, turnHead);
    if (verdict === undefined || verdict === "stale" || verdict.decision !== DECISION_REQUIRED) return undefined;
    const why = verdict.reason === "" ? "the repository requires it" : verdict.reason;
    return { entries: [{ type: "custom_message" as const, customType: REQUIRED_TYPE, content: `${ROUND_LEAD}${why}`, display: true }], continue: true };
  });
  const settle = async (event: { aborted: boolean }, ctx: ExtensionContext): Promise<void> => {
    // The paths this turn edited, unfiltered: what the repository requires is read before a remembered
    // decline is applied, because a decline answers one question and cannot silence a later policy.
    const fresh = [...edited];
    edited.clear();
    const startedWith = began;
    began = undefined;
    if (event.aborted || child || !ctx.hasUI || optedOut(ctx.cwd)) { pending = ""; return; }
    if (feedbackRun) {
      const next = pending;
      pending = "";
      if (next !== "") send(next, loopKind(next));
      return;
    }
    if (tspRun || fixRun) {
      if (tspRun) { const name = branch(ctx.cwd); if (name !== "") ranOn.add(name); }
      const notify: Notify = (message, type) => ctx.ui.notify(message, type);
      const step = await reviewFindings(ctx.cwd, env, exec, notify, tspRun);
      if (step.status !== undefined) show(ctx, step.status ?? undefined);
      if (fixRun && step.fix !== "" && step.fix === lastFix) {
        // The fix run left the tree and the items as they were: sending the same fix again would never end.
        lastFix = "";
        show(ctx, "TSP: needs your decision");
        notify(notice("the fix run changed nothing tsp findings next can see: the TSP loop stops here and needs your decision"), "warning");
        return;
      }
      lastFix = step.fix;
      const request = tspRun && !feedbackGiven ? await feedbackRequest(ctx.cwd, env, exec, notify) : "";
      if (request !== "") { pending = step.message; send(request, "feedback"); }
      else if (step.message !== "") send(step.message, loopKind(step.message));
      return;
    }
    // What the edit and write results missed: a shell command, a formatter or a delegated worker changed it.
    const known = new Set(fresh.map((p) => resolve(ctx.cwd, p)));
    for (const path of await watch.changed(ctx.cwd, startedWith, turnHead).catch(() => [] as string[])) {
      if (!known.has(path)) { known.add(path); fresh.push(path); }
    }
    if (fresh.length === 0) return;
    const verdict = await checkVerdict(ctx.cwd, env, exec, fresh, turnHead);
    if (verdict === "stale") {
      // Once per session: an install that cannot answer is worth one sentence, not one per turn.
      if (!staleNotified) {
        staleNotified = true;
        ctx.ui.notify(notice("tsp is older than this extension and cannot report a testing verdict: run `tsp update`"), "warning");
      }
      return;
    }
    if (verdict === undefined) return;
    show(ctx, statusOfVerdict(verdict));
    if (verdict.decision === DECISION_ERROR) {
      // A policy that cannot be read may mean a required run was skipped: silence would hide exactly that.
      if (!errorNotified) {
        errorNotified = true;
        const why = verdict.reason === "" ? "the repository could not say whether TSP is required" : verdict.reason;
        ctx.ui.notify(notice(`tsp check: ${why}`), "warning");
      }
      return;
    }
    if (verdict.decision === DECISION_NONE) return;
    if (verdict.decision === DECISION_REQUIRED) {
      // The repository decided this run happens; asking would be a question whose answer is already known.
      declined.clear();
      const why = verdict.reason === "" ? "the repository requires it" : verdict.reason;
      ctx.ui.notify(notice(`TSP required: ${why}`), "info");
      pi.sendUserMessage(TSP_PROMPT);
      return;
    }
    // A TSP run already ended on this branch and only its record is missing: the same question again is the repetition of #342.
    const name = branch(ctx.cwd);
    if (verdict.debt.startsWith(NO_RUN_DEBT_PREFIX) && name !== "" && ranOn.has(name)) return;
    const undecided = fresh.filter((p) => !declined.has(resolve(ctx.cwd, p)));
    if (undecided.length === 0) return;
    const owed = verdict.named ? verdict.debt : verdict.reason;
    if (owed === "") return;
    const answer = await ctx.ui.select(`${OFFER_QUESTION}\n${owed}`, [OFFER_YES, OFFER_NO]);
    if (answer === OFFER_YES) {
      declined.clear();
      pi.sendUserMessage(TSP_PROMPT);
    } else if (answer === OFFER_NO) {
      fresh.forEach((p) => declined.add(resolve(ctx.cwd, p)));
    }
  };
  pi.on("agent_settled", async (event, ctx) => {
    try { await settle(event, ctx); } finally { persist(); }
  });
}

export default function (pi: ExtensionAPI, offer: OfferOptions = {}) {
  registerOffer(pi, offer);
  const register = (name: "tsp" | "tpp") => pi.registerCommand(name, {
    description: `${name} check · feedback --summary · doctor [--mode auto|gentle] · run in this session`,
    handler: (args: string, ctx: ExtensionCommandContext) =>
      runTppCommand(args, {
        tools: pi.getAllTools(), cwd: ctx.cwd, env: process.env, hasUI: ctx.hasUI, exec: execTpp,
        notify: (message, type) => ctx.ui.notify(message, type),
        setStatus: (text) => ctx.ui.setStatus("tsp", text),
        send: (text) => pi.sendUserMessage(text),
      }),
  });
  register("tsp");
  register("tpp");
}
