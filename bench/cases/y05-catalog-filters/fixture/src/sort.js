const fields = ['name', 'price', 'rating'];

export function sortOrder(query) {
  const text = typeof query.sort === 'string' ? query.sort : '';
  const descending = text.startsWith('-');
  const field = descending ? text.slice(1) : text;
  return fields.includes(field) ? { field, descending } : { field: 'name', descending: false };
}
