export function closingNote(customer, removed) {
  const noun = removed.length === 1 ? 'export' : 'exports';
  return `${customer}: ${removed.length} ${noun} removed`;
}
