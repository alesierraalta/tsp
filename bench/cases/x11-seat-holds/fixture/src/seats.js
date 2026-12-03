// Seats of one venue and the operations a sale applies to them.

export function createVenue(seats) {
  return { seats: new Map(seats.map((seat) => [seat, 'free'])) };
}

export function state(venue, seat) {
  return venue.seats.get(seat) ?? 'unknown';
}

export function hold(venue, seat) {
  const current = venue.seats.get(seat);
  if (current === undefined) return 'unknown';
  if (current !== 'free') return 'taken';
  venue.seats.set(seat, 'held');
  return 'held';
}

export function sell(venue, seat) {
  const current = venue.seats.get(seat);
  if (current === undefined) return 'unknown';
  if (current !== 'held') return 'refused';
  venue.seats.set(seat, 'sold');
  return 'sold';
}

export function release(venue, seat) {
  const current = venue.seats.get(seat);
  if (current === undefined) return 'unknown';
  if (current === 'held') {
    venue.seats.set(seat, 'free');
    return 'released';
  }
  if (current === 'sold') return 'refused';
  return 'noop';
}
