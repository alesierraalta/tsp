import { readFileSync, readdirSync } from "node:fs";
import { totalmem } from "node:os";
import { join } from "node:path";

export const MEMORY_CEILING_MAX_MB = 8 * 1024;
export const MEMORY_CEILING_ENV = "TSP_MEMORY_CEILING_MB";
export const MEMORY_CHECK_INTERVAL_MS = 250;
const DEFAULT_PAGE_SIZE_BYTES = 4096;
let cachedPageSizeBytes: number | undefined;

export function defaultMemoryCeilingMb(totalBytes: number = totalmem()): number {
  const halfMb = Math.floor(totalBytes / (1024 * 1024) / 2);
  return Number.isFinite(halfMb) && halfMb > 0 ? Math.min(MEMORY_CEILING_MAX_MB, halfMb) : MEMORY_CEILING_MAX_MB;
}

export function memoryCeilingMbFromEnv(env: Readonly<Record<string, string | undefined>>, totalBytes: number = totalmem()): number {
  const fallback = defaultMemoryCeilingMb(totalBytes);
  const raw = env[MEMORY_CEILING_ENV]?.trim() ?? "";
  if (!/^\d+$/.test(raw)) return fallback;
  const mb = Number(raw);
  return Number.isSafeInteger(mb) && mb > 0 ? mb : fallback;
}

/** Reads AT_PAGESZ (type 6) from a Linux `/proc/self/auxv` buffer of 64-bit LE pairs; falls back to 4096. */
export function parseAuxvPageSize(buf: Uint8Array): number {
  const view = new DataView(buf.buffer, buf.byteOffset, buf.byteLength);
  for (let offset = 0; offset + 16 <= buf.byteLength; offset += 16) {
    const type = view.getBigUint64(offset, true);
    const value = view.getBigUint64(offset + 8, true);
    if (type === 0n) break;
    if (type === 6n) {
      const size = Number(value);
      return size >= 4096 && size <= 65536 && (size & (size - 1)) === 0 ? size : DEFAULT_PAGE_SIZE_BYTES;
    }
  }
  return DEFAULT_PAGE_SIZE_BYTES;
}

function readLinuxPageSizeBytes(): number {
  if (cachedPageSizeBytes !== undefined) return cachedPageSizeBytes;
  try {
    cachedPageSizeBytes = parseAuxvPageSize(readFileSync("/proc/self/auxv"));
  } catch {
    cachedPageSizeBytes = DEFAULT_PAGE_SIZE_BYTES;
  }
  return cachedPageSizeBytes;
}

export interface ProcStat {
  pid: number;
  name: string;
  ppid: number;
  startTime: string;
  rssPages: number;
}

interface MemoryOffender {
  proc: ProcStat;
  usedMb: number;
}

export interface MemoryKillEvent {
  pid: number;
  name: string;
  usedMb: number;
  ceilingMb: number;
}

interface MemoryTimer {
  unref?: () => void;
}

export interface MemoryWatcherDeps {
  rootPid?: number;
  ceilingMb?: number | (() => number);
  intervalMs?: number;
  pageSizeBytes?: number;
  readProcs?: () => readonly ProcStat[] | undefined;
  readProc?: (pid: number) => ProcStat | undefined;
  kill?: (pid: number, signal: NodeJS.Signals | number) => void;
  onKill?: (event: MemoryKillEvent) => void;
  setInterval?: (fn: () => void, ms: number) => MemoryTimer;
  clearInterval?: (timer: MemoryTimer) => void;
}

function processKey(proc: Pick<ProcStat, "pid" | "startTime">): string {
  return `${proc.pid}:${proc.startTime}`;
}

export function parseProcStat(raw: string): ProcStat | undefined {
  const open = raw.indexOf("(");
  const close = raw.lastIndexOf(")");
  if (open <= 0 || close <= open) return undefined;
  const pidRaw = raw.slice(0, open).trim();
  if (!/^\d+$/.test(pidRaw)) return undefined;
  const pid = Number(pidRaw);
  if (!Number.isSafeInteger(pid) || pid <= 0) return undefined;
  const rest = raw.slice(close + 1).trim().split(/\s+/);
  // 0-based after closing paren: state=0, ppid=1, starttime=19, rss=21.
  if (rest.length <= 21) return undefined;
  const ppidRaw = rest[1];
  const startTime = rest[19];
  const rssRaw = rest[21];
  if (!/^\d+$/.test(ppidRaw) || !/^\d+$/.test(startTime) || !/^\d+$/.test(rssRaw)) return undefined;
  const ppid = Number(ppidRaw);
  const rssPages = Number(rssRaw);
  if (!Number.isSafeInteger(ppid) || ppid < 0 || !Number.isSafeInteger(rssPages) || rssPages < 0) return undefined;
  return { pid, name: raw.slice(open + 1, close), ppid, startTime, rssPages };
}

export function descendantProcesses(
  rootPid: number,
  procs: readonly ProcStat[],
  opts?: { baseline?: ReadonlySet<string>; watched?: ReadonlySet<string> },
): ProcStat[] {
  const baseline = opts?.baseline;
  const watched = opts?.watched;
  const childrenByParent = new Map<number, ProcStat[]>();
  for (const proc of procs) {
    if (proc.ppid === proc.pid) continue;
    let list = childrenByParent.get(proc.ppid);
    if (list === undefined) {
      list = [];
      childrenByParent.set(proc.ppid, list);
    }
    list.push(proc);
  }
  const result: ProcStat[] = [];
  const visited = new Set<number>([rootPid]);
  const queue: number[] = [rootPid];
  if (watched !== undefined && watched.size > 0) {
    for (const proc of procs) {
      if (visited.has(proc.pid)) continue;
      const key = processKey(proc);
      if (!watched.has(key) || baseline?.has(key)) continue;
      visited.add(proc.pid);
      result.push(proc);
      queue.push(proc.pid);
    }
  }
  for (let i = 0; i < queue.length; i += 1) {
    const children = childrenByParent.get(queue[i]);
    if (children === undefined) continue;
    for (const child of children) {
      if (visited.has(child.pid)) continue;
      // Do not descend through processes that existed at start, sparing their whole subtree.
      if (baseline?.has(processKey(child))) continue;
      visited.add(child.pid);
      result.push(child);
      queue.push(child.pid);
    }
  }
  return result;
}

function selectMemoryOffenders(
  descendants: readonly ProcStat[],
  baseline: ReadonlySet<string>,
  ceilingMb: number,
  pageSizeBytes: number,
): MemoryOffender[] {
  const offenders: MemoryOffender[] = [];
  for (const proc of descendants) {
    if (baseline.has(processKey(proc))) continue;
    const usedMb = (proc.rssPages * pageSizeBytes) / (1024 * 1024);
    if (usedMb > ceilingMb) offenders.push({ proc, usedMb: Math.ceil(usedMb) });
  }
  return offenders;
}

export function formatMemoryKillMessage(event: MemoryKillEvent): string {
  return `TSP stopped process ${event.pid} (${event.name}): it used ${event.usedMb} MB, above the ${event.ceilingMb} MB memory ceiling (${MEMORY_CEILING_ENV}). A failing deep comparison of a large collection can do this: compare the length or a boolean first.`;
}

export function readLinuxProcStat(pid: number, procRoot: string = "/proc"): ProcStat | undefined {
  try {
    return parseProcStat(readFileSync(join(procRoot, String(pid), "stat"), "utf8"));
  } catch {
    return undefined;
  }
}

export function readLinuxProcs(procRoot: string = "/proc"): ProcStat[] | undefined {
  let entries: string[];
  try {
    entries = readdirSync(procRoot);
  } catch {
    return undefined;
  }
  const procs: ProcStat[] = [];
  for (const entry of entries) {
    if (!/^\d+$/.test(entry)) continue;
    const pid = Number(entry);
    if (!Number.isSafeInteger(pid) || pid <= 0) continue;
    const stat = readLinuxProcStat(pid, procRoot);
    if (stat !== undefined) procs.push(stat);
  }
  return procs;
}

export function createMemoryWatcher(deps: MemoryWatcherDeps = {}): { start(): void; stop(): void } {
  const rootPid = deps.rootPid ?? process.pid;
  const ceilingSetting = deps.ceilingMb ?? (() => defaultMemoryCeilingMb());
  const intervalMs = deps.intervalMs ?? MEMORY_CHECK_INTERVAL_MS;
  const pageSizeBytes = deps.pageSizeBytes ?? readLinuxPageSizeBytes();
  const readProcs = deps.readProcs ?? readLinuxProcs;
  const readProc = deps.readProc ?? readLinuxProcStat;
  const killFn = deps.kill ?? ((pid, signal) => process.kill(pid, signal));
  const onKill = deps.onKill;
  const setIntervalFn = deps.setInterval ?? ((fn, ms) => setInterval(fn, ms));
  const clearIntervalFn = deps.clearInterval ?? ((handle) => clearInterval(handle as ReturnType<typeof setInterval>));

  let timer: MemoryTimer | undefined;
  let active = false;
  let checking = false;
  let generation = 0;
  let baseline = new Set<string>();
  let watched = new Set<string>();
  const killed = new Set<string>();

  const tick = () => {
    if (!active || checking) return;
    const scanGen = generation;
    checking = true;
    try {
      const procs = readProcs();
      if (procs === undefined) return;
      const ceilingMb = typeof ceilingSetting === "function" ? ceilingSetting() : ceilingSetting;
      const descendants = descendantProcesses(rootPid, procs, { baseline, watched });
      // Rebuild watched before onKill so a stop()/start() inside onKill is not overwritten.
      watched = new Set(descendants.map(processKey));
      const offenders = selectMemoryOffenders(descendants, baseline, ceilingMb, pageSizeBytes);
      for (const offender of offenders) {
        if (!active || generation !== scanGen) return;
        const key = processKey(offender.proc);
        if (killed.has(key)) continue;
        let current: ProcStat | undefined;
        try {
          current = readProc(offender.proc.pid);
        } catch {
          continue;
        }
        if (!active || generation !== scanGen) return;
        // Re-check pid + startTime right before SIGKILL to avoid hitting a reused PID.
        if (current === undefined || processKey(current) !== key) continue;
        try {
          killFn(offender.proc.pid, "SIGKILL");
        } catch {
          continue;
        }
        if (!active || generation !== scanGen) return;
        killed.add(key);
        try {
          onKill?.({ pid: offender.proc.pid, name: offender.proc.name, usedMb: offender.usedMb, ceilingMb });
        } catch { /* ignore */ }
        if (!active || generation !== scanGen) return;
      }
    } catch { /* ignore */ } finally {
      if (generation === scanGen) checking = false;
    }
  };

  return {
    start() {
      if (active) return;
      let initial: readonly ProcStat[] | undefined;
      try {
        initial = readProcs();
      } catch {
        return;
      }
      if (initial === undefined) return;
      generation += 1;
      baseline = new Set(initial.map(processKey));
      watched = new Set<string>();
      killed.clear();
      active = true;
      try {
        timer = setIntervalFn(tick, intervalMs);
        timer?.unref?.();
      } catch {
        active = false;
        timer = undefined;
      }
    },
    stop() {
      generation += 1;
      active = false;
      checking = false;
      if (timer !== undefined) {
        try { clearIntervalFn(timer); } catch { /* ignore */ }
        timer = undefined;
      }
      baseline = new Set<string>();
      watched = new Set<string>();
      killed.clear();
    },
  };
}
