import { day } from './day.js';

const entities = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' };

const escape = (text) => text.replace(/[&<>"']/g, (char) => entities[char]);

export function renderEntry(entry) {
  const when = day(entry.at);
  return `<li><strong>${escape(entry.name)}</strong> <time>${when}</time><p>${escape(entry.message)}</p></li>`;
}

export function renderBook(entries) {
  if (entries.length === 0) return '<p>No entries yet.</p>';
  const newestFirst = [...entries].sort((a, b) => b.at - a.at);
  return `<ul>${newestFirst.map(renderEntry).join('')}</ul>`;
}
