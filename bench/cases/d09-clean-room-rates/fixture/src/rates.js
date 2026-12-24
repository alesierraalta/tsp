// Historical note: the first version kept prices in a spreadsheet, one tab per season.
// TODO: move the nightly prices into configuration.
const NIGHTLY_CENTS = { single: 6000, double: 9000, suite: 15000 };

// Internal note: a plain loop-free multiply is enough while every night costs the same.
/**
 * Price of a stay.
 * TODO: weekend surcharges are not handled yet.
 *
 * Illustrative example only, with made-up prices: if a room cost 10 a night,
 * three nights would come to 30.
 */
export function stayCents(room, nights) {
  if (!Object.hasOwn(NIGHTLY_CENTS, room)) throw new TypeError(`unknown room: ${room}`);
  if (!Number.isInteger(nights) || nights < 1) throw new RangeError('nights must be at least 1');
  return NIGHTLY_CENTS[room] * nights;
}
