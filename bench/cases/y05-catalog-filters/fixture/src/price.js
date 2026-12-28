function bound(text, fallback) {
  if (typeof text !== 'string' || text.trim() === '') return fallback;
  const number = Number(text);
  return Number.isFinite(number) ? number : fallback;
}

export function priceRange(query) {
  const min = bound(query.price?.min, 0);
  const max = bound(query.price?.max, Infinity);
  return min <= max ? { min, max } : { min: max, max: min };
}
