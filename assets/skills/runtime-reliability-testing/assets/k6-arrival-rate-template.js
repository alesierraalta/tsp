import http from 'k6/http';
import { check } from 'k6';
import { Trend, Rate } from 'k6/metrics';

const customLatency = new Trend('target_custom_latency', true);
const errorRate = new Rate('target_error_rate');
const failClosed = (message) => {
  console.error(`CONFIGURATION ERROR: ${message}`);
  throw new Error(message); // Abort k6 during init; never run with example defaults.
};
const required = (name) => {
  const value = __ENV[name];
  if (typeof value !== 'string' || value.trim() === '') failClosed(`${name} is required`);
  return value.trim();
};
const requiredNumber = (name, predicate, description) => {
  const value = Number(required(name));
  if (!Number.isFinite(value) || !predicate(value)) failClosed(`${name} must be ${description}`);
  return value;
};
const validDuration = (value) => typeof value === 'string' && /^(?:\d+(?:\.\d+)?)(?:ms|s|m|h)$/.test(value) && Number.parseFloat(value) > 0;
const requiredDuration = (name) => {
  const value = required(name);
  if (!validDuration(value)) failClosed(`${name} must be a positive k6 duration`);
  return value;
};
const parseStages = () => {
  const raw = required('TARGET_STAGES');
  let parsed;
  try {
    parsed = JSON.parse(raw);
  } catch (error) {
    failClosed(`TARGET_STAGES must be valid JSON: ${error.message}`);
  }
  if (!Array.isArray(parsed) || parsed.length === 0 || parsed.some((stage) => (
    !stage || !validDuration(stage.duration) || !Number.isFinite(Number(stage.target)) || Number(stage.target) < 0
  ))) failClosed('TARGET_STAGES must be a non-empty array of { duration, target }');
  return parsed;
};

const TARGET_URL = required('TARGET_URL');
const TARGET_STAGES = parseStages();
const TARGET_TIME_UNIT = requiredDuration('TARGET_TIME_UNIT');
const TARGET_START_RATE = requiredNumber('TARGET_START_RATE', (value) => value > 0, 'a positive arrival rate');
const TARGET_PREALLOCATED_VUS = requiredNumber('TARGET_PREALLOCATED_VUS', Number.isInteger, 'a positive integer');
const TARGET_MAX_VUS = requiredNumber('TARGET_MAX_VUS', Number.isInteger, 'a positive integer');
if (TARGET_PREALLOCATED_VUS < 1 || TARGET_MAX_VUS < TARGET_PREALLOCATED_VUS) {
  failClosed('TARGET_MAX_VUS must be an integer at least TARGET_PREALLOCATED_VUS');
}
const TARGET_P95_MS = requiredNumber('TARGET_P95_MS', (value) => value > 0, 'a positive p95 SLO in milliseconds');
const TARGET_P99_MS = requiredNumber('TARGET_P99_MS', (value) => value > 0, 'a positive p99 SLO in milliseconds');
const TARGET_HTTP_ERROR_RATE = requiredNumber('TARGET_HTTP_ERROR_RATE', (value) => value >= 0 && value <= 1, 'an error rate from 0 to 1');
const TARGET_ERROR_RATE = requiredNumber('TARGET_ERROR_RATE', (value) => value >= 0 && value <= 1, 'an error rate from 0 to 1');
const TARGET_SUCCESS_STATUS = requiredNumber('TARGET_SUCCESS_STATUS', (value) => Number.isInteger(value) && value >= 200 && value < 600, 'an HTTP status code');
const TARGET_RESPONSE_FIELDS = required('TARGET_RESPONSE_FIELDS').split(',').map((field) => field.trim()).filter(Boolean);
if (TARGET_RESPONSE_FIELDS.length === 0) failClosed('TARGET_RESPONSE_FIELDS must name at least one top-level response field');
const REQUEST_TIMEOUT = requiredDuration('TARGET_TIMEOUT');

export const options = {
  scenarios: { open_model_workload: {
    executor: 'ramping-arrival-rate',
    startRate: TARGET_START_RATE,
    timeUnit: TARGET_TIME_UNIT,
    preAllocatedVUs: TARGET_PREALLOCATED_VUS,
    maxVUs: TARGET_MAX_VUS,
    stages: TARGET_STAGES,
  } },
  thresholds: {
    http_req_duration: [`p(95)<${TARGET_P95_MS}`, `p(99)<${TARGET_P99_MS}`],
    http_req_failed: [`rate<${TARGET_HTTP_ERROR_RATE}`],
    target_error_rate: [`rate<${TARGET_ERROR_RATE}`],
    dropped_iterations: ['count==0'], // Exhausted VUs makes the result INCONCLUSIVE.
  },
};

// Target owners provide the success status and required response fields as the contract oracle.
export function validateResponse(res) {
  if (res.status !== TARGET_SUCCESS_STATUS || typeof res.body !== 'string') return false;
  let body;
  try {
    body = JSON.parse(res.body);
  } catch (error) {
    return false;
  }
  return body !== null && typeof body === 'object' && !Array.isArray(body)
    && TARGET_RESPONSE_FIELDS.every((field) => Object.prototype.hasOwnProperty.call(body, field));
}

export default function () {
  const res = http.post(`${TARGET_URL}/api/v1/workload`, JSON.stringify({ timestamp: Date.now(), action: 'probe' }), {
    headers: { 'Content-Type': 'application/json' }, timeout: REQUEST_TIMEOUT,
  });
  customLatency.add(res.timings.duration);
  const ok = check(res, {
    'status and response shape are valid': (r) => validateResponse(r),
  });
  errorRate.add(!ok);
}

export function handleSummary(data) {
  if ((data.metrics.dropped_iterations?.values?.count || 0) > 0)
    console.warn('INCONCLUSIVE: dropped_iterations > 0; maxVUs was exhausted');
  return {};
}
