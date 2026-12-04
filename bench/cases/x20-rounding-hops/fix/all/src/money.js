// Money helpers shared by pricing, tax and invoices. Amounts are numbers of currency units.

export function roundCents(amount) {
  return Math.round(amount * 100 + 1e-9) / 100;
}

export function roundHalfEven(amount) {
  const cents = amount * 100;
  const down = Math.floor(cents);
  if (Math.abs(cents - down - 0.5) < 1e-9) return (down % 2 === 0 ? down : down + 1) / 100;
  return Math.round(cents) / 100;
}

export function format(amount) {
  return amount.toFixed(2);
}
