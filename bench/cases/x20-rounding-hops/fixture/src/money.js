// Money helpers shared by pricing, tax and invoices. Amounts are numbers of currency units.

export function roundCents(amount) {
  const cents = amount * 100;
  const floor = Math.floor(cents);
  const diff = cents - floor;
  if (Math.abs(diff - 0.5) < 1e-9) return (floor % 2 === 0 ? floor : floor + 1) / 100;
  return Math.round(cents) / 100;
}

export function format(amount) {
  return amount.toFixed(2);
}
