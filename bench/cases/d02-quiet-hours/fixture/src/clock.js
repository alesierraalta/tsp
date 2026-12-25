/**
 * Parses a 24-hour "HH:MM" string into minutes after midnight.
 *
 * @param {string} text
 * @returns {number}
 */
export function parseClock(text) {
  const match = /^([01]\d|2[0-3]):([0-5]\d)$/.exec(text);
  if (!match) throw new TypeError(`not a clock time: ${text}`);
  return Number(match[1]) * 60 + Number(match[2]);
}
