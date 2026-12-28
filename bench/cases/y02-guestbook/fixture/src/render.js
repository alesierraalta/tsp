import { day } from './day.js';

export function renderEntry(entry) {
  const when = day(entry.at);
  return `<li><strong>${entry.name}</strong> <time>${when}</time><p>${entry.message}</p></li>`;
}

export function renderBook(entries) {
  if (entries.length === 0) return '<p>No entries yet.</p>';
  const newestFirst = [...entries].sort((a, b) => b.at - a.at);
  return `<ul>${newestFirst.map(renderEntry).join('')}</ul>`;
}
