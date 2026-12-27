import { isQuiet } from './quiet.js';

export class Outbox {
  constructor(window) {
    this.window = window;
    this.sent = [];
    this.held = [];
  }

  /**
   * Sends a message now, or holds it while the recipient is in quiet hours.
   *
   * @returns {'sent' | 'held'}
   */
  deliver(message, time) {
    if (isQuiet(this.window, time)) {
      this.held.push(message);
      return 'held';
    }
    this.sent.push(message);
    return 'sent';
  }

  flush(time) {
    if (isQuiet(this.window, time)) return 0;
    const count = this.held.length;
    this.sent.push(...this.held.splice(0));
    return count;
  }
}
