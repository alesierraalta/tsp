import { parseClock } from './clock.js';

/**
 * Tells whether a time of day falls inside a quiet window.
 * The window includes `from` and excludes `to`, and a window whose `to` is earlier than its `from` runs past midnight.
 *
 * @param {{ from: string, to: string }} window
 * @param {string} time "HH:MM"
 * @returns {boolean}
 */
export function isQuiet(window, time) {
  const from = parseClock(window.from);
  const to = parseClock(window.to);
  const now = parseClock(time);
  if (to < from) return now >= from || now < to;
  return now >= from && now < to;
}
