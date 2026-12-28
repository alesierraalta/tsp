export const BUILT_IN = {
  retries: 2,
  backoff: { baseMs: 100, maxMs: 5000 },
  headers: { 'x-client': 'job-queue' },
};

const GROUPS = ['backoff', 'headers'];

function isCount(value) {
  return Number.isInteger(value) && value >= 0;
}

export function applyOptions(defaults, options) {
  const settings = structuredClone(defaults);
  for (const [name, value] of Object.entries(options)) {
    if (!Object.hasOwn(BUILT_IN, name)) throw new TypeError(`unknown option ${name}`);
    if (value === undefined) continue;
    if (GROUPS.includes(name)) {
      if (typeof value !== 'object' || value === null) throw new TypeError(`${name} must be an object`);
      settings[name] = Object.assign(settings[name], value);
    } else {
      settings[name] = value;
    }
  }
  if (!isCount(settings.retries)) throw new TypeError('retries must be a whole number');
  if (!isCount(settings.backoff.baseMs) || !isCount(settings.backoff.maxMs)) {
    throw new TypeError('backoff times must be whole numbers');
  }
  return settings;
}

export function retryDelay({ baseMs, maxMs }, attempt) {
  return Math.min(maxMs, baseMs * 2 ** (attempt - 1));
}
