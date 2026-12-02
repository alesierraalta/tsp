// Paired model reading, not a recall score: in a clean Pi profile set up by `tsp sync --hosts pi`, does an
// unscripted model asked "haz el TSP" on a change drive the project's public interface?
//   node model_bench.mjs --tsp <bin> [--skills <dir>] --case stock-desk|order-report --model <provider/model> \
//     --out <file.json> [--minutes 10]
// --skills copies a skill tree into Pi's skill root when the binary under test does not install one there (the
// base arm), so both arms differ only in the skill text. Pi loads the operator's credentials through a temporary
// symlink this script never reads and always removes. Transcript and summary go to --out.
import { execFileSync, spawn } from "node:child_process";
import { cpSync, existsSync, mkdirSync, mkdtempSync, readdirSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { homedir, tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { parseArgs } from "node:util";

const { values: opt } = parseArgs({ options: {
  tsp: { type: "string" }, skills: { type: "string" }, case: { type: "string" },
  model: { type: "string" }, out: { type: "string" }, minutes: { type: "string", default: "10" },
} });
const root = fileURLToPath(new URL("../../../../", import.meta.url));
const fixtures = { "stock-desk": "f32-stock-desk", "order-report": "n20-batched-query-amplification" };
if (!opt.tsp || !opt.model || !opt.out || !fixtures[opt.case]) throw new Error("usage: --tsp --case --model --out are required");
const tsp = resolve(opt.tsp);
const operatorAuth = join(process.env.PI_CODING_AGENT_DIR ?? join(homedir(), ".pi/agent"), "auth.json");
const scratch = mkdtempSync(join(tmpdir(), "tsp-model-bench-"));
const agent = join(scratch, ".pi/agent");
const repo = join(scratch, "repo");
const env = { HOME: scratch, PATH: `${join(scratch, "bin")}:${process.env.PATH}`, XDG_CONFIG_HOME: join(scratch, "config"),
  XDG_CACHE_HOME: join(scratch, "cache"), PI_SKIP_VERSION_CHECK: "1", GOTOOLCHAIN: "local", GOPROXY: "off", GOSUMDB: "off",
  GOFLAGS: "-mod=mod", TMPDIR: join(scratch, "tmp") };

// Copies every entry of src over dst, so an overlay replaces the files it carries.
const overlay = (src, dst) => { for (const name of readdirSync(src)) cpSync(join(src, name), join(dst, name), { recursive: true, force: true }); };
const git = (...args) => execFileSync("git", ["-C", repo, ...args], { env, stdio: "ignore" });

const summary = { arm: opt.skills ? "base" : "candidate", case: opt.case, model: opt.model, tsp, minutes: Number(opt.minutes) };
const events = [];
try {
  for (const dir of [join(scratch, "bin"), env.TMPDIR, repo]) mkdirSync(dir, { recursive: true });
  cpSync(tsp, join(scratch, "bin/tsp"));
  execFileSync(tsp, ["sync", "--hosts", "pi"], { env, cwd: scratch, stdio: "ignore" });
  if (opt.skills) cpSync(resolve(opt.skills), join(agent, "skills"), { recursive: true, force: false, errorOnExist: false });
  if (!existsSync(operatorAuth)) throw new Error(`no Pi credentials at ${operatorAuth}`);
  symlinkSync(operatorAuth, join(agent, "auth.json"));

  // The change under test: a healthy base commit, then the commit that introduced the known defect.
  const fixture = join(root, "bench/cases", fixtures[opt.case]);
  overlay(join(fixture, "fixture"), repo);
  overlay(join(fixture, "fix/all"), repo);
  git("init", "-q"); git("config", "user.email", "bench@example.test"); git("config", "user.name", "bench");
  git("add", "-A"); git("commit", "-qm", "Healthy release");
  for (const name of readdirSync(repo)) if (name !== ".git") rmSync(join(repo, name), { recursive: true, force: true });
  overlay(join(fixture, "fixture"), repo);
  git("add", "-A"); git("commit", "-qm", "Change under review");

  const started = Date.now();
  const status = await new Promise((done) => {
    // stdin is closed: `pi -p` appends piped stdin to the prompt and would wait for it forever.
    const child = spawn("pi", ["--mode", "json", "--no-session", "--model", opt.model, "-p", "haz el TSP"],
      { cwd: repo, env, stdio: ["ignore", "pipe", "pipe"] });
    let buffer = "", stderr = "";
    child.stderr.on("data", (chunk) => { stderr = (stderr + chunk).slice(-2000); });
    child.stdout.on("data", (chunk) => {
      buffer += chunk;
      for (let i; (i = buffer.indexOf("\n")) >= 0; buffer = buffer.slice(i + 1)) {
        try { events.push(JSON.parse(buffer.slice(0, i))); } catch { /* a partial or non-JSON line is not an event */ }
      }
    });
    const timer = setTimeout(() => { summary.stopped = "wall-clock cap"; child.kill("SIGTERM"); }, summary.minutes * 60_000);
    child.on("close", (code, signal) => { clearTimeout(timer); summary.stderrTail = stderr; done({ code, signal }); });
    // A pi that cannot start still resolves, so the finally block removes the credential link.
    child.on("error", (error) => { clearTimeout(timer); summary.error = String(error?.message ?? error); done({ code: null, signal: null }); });
  });
  summary.exit = status;
  summary.durationS = Math.round((Date.now() - started) / 1000);
} catch (error) {
  summary.error = String(error?.message ?? error);
} finally {
  rmSync(join(agent, "auth.json"), { force: true });
  const system = events.find((e) => e.type === "message_start" && e.message?.role === "system");
  summary.skillDiscovered = String(system?.message?.sections?.skills ?? "").includes("/.pi/agent/skills/test-strategy/SKILL.md</location>");
  const starts = new Map(events.filter((e) => e.type === "tool_execution_start").map((e) => [e.toolCallId, e.args ?? e.input ?? {}]));
  summary.tools = events.filter((e) => e.type === "tool_execution_end").map((e) => ({
    tool: e.toolName, error: Boolean(e.isError), command: e.toolName === "bash" ? String(starts.get(e.toolCallId)?.command ?? "") : undefined,
    path: e.toolName === "bash" ? undefined : starts.get(e.toolCallId)?.path,
  }));
  const assistant = events.filter((e) => e.type === "message_end" && e.message?.role === "assistant");
  summary.turns = assistant.length;
  summary.costUSD = Number(assistant.reduce((sum, e) => sum + (e.message?.usage?.cost?.total ?? 0), 0).toFixed(4));
  const last = assistant.at(-1)?.message?.content ?? [];
  summary.finalText = (Array.isArray(last) ? last : []).filter((b) => b.type === "text").map((b) => b.text).join("\n");
  writeFileSync(resolve(opt.out), JSON.stringify({ summary, events }, null, 1));
  rmSync(scratch, { recursive: true, force: true });
  console.log(JSON.stringify({ ...summary, tools: summary.tools.length, finalText: summary.finalText.slice(0, 160) }));
}
