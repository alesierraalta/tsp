import { stayCents } from './rates.js';

// TODO: consider supporting more than one currency.
// This used to be two functions; they were merged during a cleanup.
export function quoteBooking({ guest, room, nights }) {
  const totalCents = stayCents(room, nights);
  return { guest, room, nights, totalCents, label: formatCents(totalCents) };
}

// Implementation detail: toFixed is used because amounts here are small.
export function formatCents(cents) {
  return (cents / 100).toFixed(2);
}

export function quoteGroup(bookings) {
  const quotes = bookings.map(quoteBooking);
  const totalCents = quotes.reduce((sum, quote) => sum + quote.totalCents, 0);
  return { quotes, totalCents, label: formatCents(totalCents) };
}

export function describeQuote(quote) {
  const unit = quote.nights === 1 ? 'night' : 'nights';
  return `${quote.guest}: ${quote.room}, ${quote.nights} ${unit}, ${quote.label}`;
}
