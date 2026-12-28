import { createExpander } from './macros.js';
import { plain, renderTable } from './table.js';

export function renderPage({ title, caption, columns, rows, macros }) {
  if (typeof title !== 'string' || title.trim() === '') throw new TypeError('a title is required');
  const table = renderTable({ columns, rows, caption }, createExpander(macros));
  return [
    '<!doctype html>',
    '<html lang="en">',
    `<head><meta charset="utf-8"><title>${plain(title)}</title></head>`,
    '<body>',
    `<h1>${plain(title)}</h1>`,
    table,
    '</body>',
    '</html>',
    '',
  ].join('\n');
}
