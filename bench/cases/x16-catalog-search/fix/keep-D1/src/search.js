// Catalog search for the storefront: ranked results for a query, optionally narrowed by filters.

const words = (text) => text.toLowerCase().split(/[^\p{L}\p{M}\p{N}]+/u).filter(Boolean);

function score(item, terms) {
  const title = words(item.title);
  const body = words(item.description);
  return terms.reduce((sum, term) => sum + (title.includes(term) ? 3 : 0) + (body.includes(term) ? 1 : 0), 0);
}

export function search(items, query, filters = {}) {
  const terms = words(query);
  return items
    .map((item) => ({ item, score: score(item, terms) }))
    .filter(({ item, score }) => (score > 0 || filters.inStock) && matches(item, filters))
    .sort((a, b) => b.score - a.score || a.item.price - b.item.price || (a.item.id < b.item.id ? -1 : 1))
    .map(({ item }) => item.id);
}

function matches(item, filters) {
  if (filters.inStock && item.stock <= 0) return false;
  if (filters.maxPrice !== undefined && item.price > filters.maxPrice) return false;
  if (filters.category !== undefined && item.category !== filters.category) return false;
  return true;
}
