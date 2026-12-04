// Amount and category fields of the bank's export.

const CATEGORIES = [
  ['groceries', /market|grocer|bakery/i],
  ['transport', /metro|taxi|fuel|parking/i],
  ['housing', /rent|electric|water|gas bill/i],
];

export function parseAmount(raw) {
  const negative = raw.endsWith('-');
  const digits = raw.replace(/-$/, '').split('\u00a0').join('').replace(',', '.');
  const value = Math.round(Number(digits) * 100);
  return negative ? -value : value;
}

export function categoryOf(description) {
  for (const [name, pattern] of CATEGORIES) {
    if (pattern.test(description)) return name;
  }
  return 'other';
}
