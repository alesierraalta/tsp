export class EntryError extends Error {}

const clean = (value) => String(value ?? '').trim().replace(/\s+/g, ' ');

const cut = (text, length) => Array.from(text).slice(0, length).join('');

export function createEntry(form, at) {
  const message = cut(clean(form?.message), 500);
  if (!message) throw new EntryError('a message is required');
  return { name: cut(clean(form?.name), 40) || 'Anonymous', message, at };
}
