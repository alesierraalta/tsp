import { execFile } from "node:child_process";
import { randomBytes } from "node:crypto";
import { Buffer } from "node:buffer";
import { TSP_BIN } from "./protocol.ts";
import type { ExecOpts } from "./protocol.ts";

// --- Usage telemetry (#491) -------------------------------------------------------------------
// The extension is the host the ledger measures: it mints a run id, hands it to every tsp it spawns through
// TSP_RUN_ID, and reports the run's usage to `tsp telemetry record` on settle. The record is the same closed shape
// internal/telemetry/record.go validates, so anything free-form here is a refusal there — never a line in the ledger.
export const RUN_ID_ENV = "TSP_RUN_ID";
const RUN_ID_RE = /^[A-Za-z0-9._:-]{1,128}$/;
export const MODEL_RE = /^[A-Za-z0-9._:/@-]{1,128}$/;
export const TOOL_NAME_RE = /^[A-Za-z0-9_.:-]{1,64}$/;
export const MAX_TELEMETRY_TOOLS = 200;
export const MAX_TELEMETRY_TURNS = 5000;

export type OfferOutcome = "accepted" | "declined" | "aborted" | "none";
export interface TelemetryTokens { input?: number; output?: number; cache_read?: number; cache_write?: number }
export interface TelemetryHost {
  model?: string; turns: number; tool_calls: number; tool_errors: number; compactions: number;
  wall_ms: number; first_tsp_ms?: number; tokens?: TelemetryTokens; cost_usd?: number;
  per_turn?: TelemetryTokens[]; tools?: Record<string, number>; offer: OfferOutcome;
}
export interface TelemetryRecord { source: "pi"; run_id?: string; session?: string; host: TelemetryHost }
export type TelemetrySink = (record: TelemetryRecord, opts: ExecOpts) => void | Promise<void>;

/** A run id in the one shape the ledger accepts: tunable only so a test can pin the bytes it mints. */
export function mintRunId(now: number = Date.now(), random: () => Buffer = () => randomBytes(4)): string {
  const id = `tsp-${now}-${random().toString("hex")}`;
  return RUN_ID_RE.test(id) ? id : `tsp-${now}-${randomBytes(4).toString("hex")}`;
}

/** A session id the ledger would accept, or undefined: a host id outside the pattern is omitted, never refused. */
export function telemetrySession(id: unknown): string | undefined {
  return typeof id === "string" && RUN_ID_RE.test(id) ? id : undefined;
}

/** Sends one host event to `tsp telemetry record` on stdin. It resolves silently on every failure: a missing tsp, a
 * refused event or telemetry switched off must never surface in the session. */
export function sendTelemetry(record: TelemetryRecord, opts: ExecOpts): Promise<void> {
  return new Promise((resolve) => {
    let child: ReturnType<typeof execFile>;
    try {
      child = execFile(TSP_BIN, ["telemetry", "record"], { cwd: opts.cwd, env: opts.env as NodeJS.ProcessEnv, encoding: "utf8" }, () => resolve());
    } catch {
      resolve();
      return;
    }
    child.on?.("error", () => resolve());
    try { child.stdin?.end(JSON.stringify(record)); } catch { resolve(); }
  });
}

interface RunUsage {
  startedAt: number;
  firstTspMs: number | undefined;
  turns: number;
  input: number; output: number; cacheRead: number; cacheWrite: number; hasTokens: boolean;
  cost: number; hasCost: boolean;
  perTurn: TelemetryTokens[];
  tools: Map<string, number>;
  toolCalls: number; toolErrors: number; compactions: number;
  model: string | undefined;
}
export const emptyUsage = (): RunUsage => ({
  startedAt: Date.now(), firstTspMs: undefined, turns: 0,
  input: 0, output: 0, cacheRead: 0, cacheWrite: 0, hasTokens: false,
  cost: 0, hasCost: false, perTurn: [], tools: new Map(), toolCalls: 0, toolErrors: 0, compactions: 0, model: undefined,
});
export const countOf = (value: unknown): number | undefined =>
  typeof value === "number" && Number.isFinite(value) && value >= 0 ? value : undefined;
