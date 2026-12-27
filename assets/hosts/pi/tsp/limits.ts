export const CHILD_TIMEOUT_MS = 10 * 60 * 1000;
/** The env var that raises (or lowers) the child's wall-clock timeout, in whole milliseconds, without a rebuild. */
export const CHILD_TIMEOUT_ENV = "TSP_CHILD_TIMEOUT_MS";

/** The configured child timeout: a positive whole number of milliseconds, or the default when unset or unusable. */
export function childTimeoutFromEnv(env: Readonly<Record<string, string | undefined>>): number {
  const raw = env[CHILD_TIMEOUT_ENV]?.trim() ?? "";
  if (!/^\d+$/.test(raw)) return CHILD_TIMEOUT_MS;
  const ms = Number(raw);
  return Number.isSafeInteger(ms) && ms > 0 ? ms : CHILD_TIMEOUT_MS;
}

/** The bash timeout ceiling: a positive whole number of seconds, or the default when unset or unusable (#769). */
export function bashTimeoutCeilingFromEnv(env: Readonly<Record<string, string | undefined>>): number {
  const raw = env[BASH_TIMEOUT_CEILING_ENV]?.trim() ?? "";
  if (!/^\d+$/.test(raw)) return BASH_TIMEOUT_CEILING_SECONDS;
  const secs = Number(raw);
  return Number.isSafeInteger(secs) && secs > 0 ? secs : BASH_TIMEOUT_CEILING_SECONDS;
}

/** Ceiling (seconds) on each bash command's timeout while a TSP run or its fix turn is active (#769, #818): a model
 * that passes 120000 thinking milliseconds gets 10 minutes, not 33 hours. One constant, one env var to change it. */
export const BASH_TIMEOUT_CEILING_SECONDS = 10 * 60;
/** The env var that changes the bash timeout ceiling, in whole seconds. Unset or unusable falls back to the default. */
export const BASH_TIMEOUT_CEILING_ENV = "TSP_BASH_TIMEOUT_CEILING_SECONDS";
