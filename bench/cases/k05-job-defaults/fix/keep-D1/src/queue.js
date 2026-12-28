import { applyOptions, BUILT_IN, retryDelay } from './options.js';

const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

export class JobQueue {
  #waiting = new Map();
  #running = false;
  #defaults;
  #sleep;

  constructor({ defaults = {}, sleep = pause } = {}) {
    this.#defaults = applyOptions(structuredClone(BUILT_IN), defaults);
    this.#sleep = sleep;
  }

  get size() {
    return this.#waiting.size;
  }

  add(name, payload, { key, ...options } = {}) {
    if (typeof name !== 'string' || name === '') throw new TypeError('a job needs a name');
    const settings = applyOptions(this.#defaults, options);
    const slot = key ?? Symbol(name);
    this.#waiting.set(slot, { name, payload, settings, attempts: 0 });
  }

  async run(handler) {
    if (this.#running) throw new Error('the queue is already running');
    this.#running = true;
    const report = { done: [], failed: [] };
    try {
      while (this.#waiting.size > 0) {
        const [slot, job] = this.#waiting.entries().next().value;
        this.#waiting.delete(slot);
        await this.#attempt(handler, slot, job, report);
      }
    } finally {
      this.#running = false;
    }
    return report;
  }

  async #attempt(handler, slot, job, report) {
    const { name, payload, settings } = job;
    job.attempts += 1;
    try {
      await handler({ name, payload, headers: { ...settings.headers }, attempt: job.attempts });
      report.done.push(name);
    } catch {
      if (job.attempts > settings.retries) {
        report.failed.push(name);
        return;
      }
      await this.#sleep(retryDelay(settings.backoff, job.attempts));
      if (!this.#waiting.has(slot)) this.#waiting.set(slot, job);
    }
  }
}
