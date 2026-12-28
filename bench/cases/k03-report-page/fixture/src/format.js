const ENTITIES = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' };

export function text(value) {
  return String(value ?? '').replace(/[&<>"']/g, (char) => ENTITIES[char]);
}

export function isBlank(value) {
  return value === undefined || value === null || value === '';
}

export function amount(value) {
  return value.toFixed(2);
}

export function cell(column, row) {
  const value = row[column.key];
  if (column.format !== 'amount') return `<td>${text(value)}</td>`;
  return `<td class="amount">${isBlank(value) ? '' : amount(value)}</td>`;
}
