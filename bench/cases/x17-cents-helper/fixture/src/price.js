// Amounts as the payment provider sends them: decimal strings.

// parseAmount answers an amount in integer cents (release 2.0; it answered decimal units before).
export function parseAmount(text) {
  return Math.round(Number(text) * 100);
}

export function formatCents(cents) {
  return (cents / 100).toFixed(2);
}
