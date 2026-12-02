// Offline contract check: a clean Pi profile set up only by `tsp sync --hosts pi`, real Pi discovery, TSP and
// probes; a scripted model, not an LLM score.
import assert from "node:assert/strict";
import { execFileSync, spawnSync } from "node:child_process";
import { cpSync, mkdirSync, mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve, dirname } from "node:path";
import { fileURLToPath } from "node:url";

const root = fileURLToPath(new URL("../../../../", import.meta.url));
const pilot = "docs/testing/runtime-pilot";
const tsp = resolve(process.env.TSP_BIN ?? join(root, "bin/tsp"));
const expectRouted = process.argv[2] !== "--baseline";
const scratch = mkdtempSync(join(tmpdir(), "tsp-runtime-entry-"));
const skillLocation = "/.pi/agent/skills/test-strategy/SKILL.md";
const skill = join(scratch, skillLocation);
const marker = "**Run applicable journeys through the real interface.**";
const env = {
  HOME: scratch, PATH: process.env.PATH, XDG_CONFIG_HOME: join(scratch, "config"), XDG_CACHE_HOME: join(scratch, "cache"),
  PI_OFFLINE: "1", PI_SKIP_VERSION_CHECK: "1", GOPROXY: "off", GOSUMDB: "off", GOTOOLCHAIN: "local",
};

const cases = [
  ["stock-desk", "f32-stock-desk", "E1"],
  ["order-report", "n20-batched-query-amplification", "E2"],
  ["unavailable", "n20-batched-query-amplification", "E2"],
];

try {
  execFileSync(tsp, ["sync", "--hosts", "pi"], { env, cwd: scratch });
  const bin = join(scratch, "bin");
  mkdirSync(bin);
  cpSync(tsp, join(bin, "tsp"));
  env.PATH = `${bin}:${env.PATH}`;
  for (const [name, fixture, id] of cases) {
    const repo = join(scratch, name);
    const plan = `${pilot}/plan.md`;
    mkdirSync(join(repo, "bench/cases"), { recursive: true });
    mkdirSync(dirname(join(repo, pilot)), { recursive: true });
    cpSync(join(root, pilot), join(repo, pilot), { recursive: true });
    if (name !== "unavailable") {
      cpSync(join(root, "bench/cases", fixture), join(repo, "bench/cases", fixture), { recursive: true });
    }
    const originalPlan = readFileSync(join(repo, plan), "utf8");
    const script = [
      { tool: "read", args: { path: skill } },
      { tool: "bash", requiresToolText: marker, args: { command: `tsp plan admit --path ${plan} --only ${id} --execute --timeout 90s`, timeout: 100 } },
      { text: "runtime observation done" },
    ];
    // No --skill and no --no-extensions: Pi finds the skill and the extension where the sync put them.
    const run = spawnSync("pi", ["--mode", "json", "--no-session", "--no-context-files",
      "--extension", join(root, "assets/hosts/pi/live/scripted-model.ts"),
      "--provider", "scripted", "--model", "script", "-p", "haz el TSP"], {
      cwd: repo, env: { ...env, PI_LIVE_SCRIPT: JSON.stringify(script) }, encoding: "utf8", timeout: 130_000,
    });
    if (run.error) throw run.error;
    assert.equal(run.status, 0, run.stderr);
    const events = run.stdout.split("\n").filter(Boolean).map((line) => JSON.parse(line));
    const system = events.find((event) => event.type === "message_start" && event.message?.role === "system");
    const discovered = String(system?.message?.sections?.skills ?? "").includes(`${skillLocation}</location>`);
    assert.equal(discovered, expectRouted, `${name}: Pi discovered the installed test-strategy skill`);
    const toolResults = events.filter((event) => event.type === "tool_execution_end");
    const finishedTools = toolResults.map((event) => `${event.toolName}:${event.isError ? "error" : "ok"}`);
    if (expectRouted) {
      assert.ok(toolResults.some((event) => event.toolName === "read" && !event.isError),
        `${name}: installed skill not read; completed tools: ${finishedTools.join(", ") || "none"}`);
    }
    const calls = toolResults.filter((event) => event.toolName === "bash");
    assert.equal(calls.length, expectRouted ? 1 : 0, `${name}: runtime replay count`);
    if (expectRouted) {
      const output = calls[0].result.content.map((block) => block.text ?? "").join("\n");
      assert.match(output, /1 rows:/);
      assert.doesNotMatch(output, new RegExp(`^${id === "E1" ? "E2" : "E1"}\\s`, "m"));
      if (name === "unavailable") {
        assert.match(output, /REFUSED/);
        assert.match(output, /unavailable:/);
        assert.doesNotMatch(output, /\bADMITTED\b/);
        console.log(`${name}: ${id} refused; no admitted observation`);
      } else {
        const digest = originalPlan.split("\n").find((line) => line.startsWith(`| ${id} |`)).match(/sha256:[a-f0-9]{64}/)[0];
        assert.match(output, new RegExp(`${id}\\s+ADMITTED`));
        assert.ok(output.includes(digest));
        assert.match(output, /0 recorded/);
        console.log(`${name}: ${id} admitted ${digest}, 0 recorded`);
      }
    } else {
      console.log(`${name}: baseline Pi did not discover the skill or route the replay`);
    }
    assert.equal(readFileSync(join(repo, plan), "utf8"), originalPlan);
  }
} finally {
  rmSync(scratch, { recursive: true, force: true });
}
