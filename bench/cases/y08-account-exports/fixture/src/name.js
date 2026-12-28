export function exportName(customer, year, month) {
  if (!Number.isInteger(month) || month < 1 || month > 12) throw new RangeError('month must be 1 to 12');
  if (!Number.isInteger(year) || year < 1000 || year > 9999) throw new RangeError('year must have four digits');
  return `${customer}-${year}-${String(month).padStart(2, '0')}.csv`;
}
