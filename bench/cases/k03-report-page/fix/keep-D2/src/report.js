import { amount, cell, isBlank, text } from './format.js';
import { groupRows, sum } from './groups.js';

function check(rows, columns) {
  if (!Array.isArray(rows)) throw new TypeError('rows must be a list');
  if (!Array.isArray(columns) || columns.length === 0) throw new TypeError('columns are required');
  for (const { key, format } of columns) {
    if (format !== 'amount') continue;
    for (const row of rows) {
      if (!isBlank(row[key]) && !Number.isFinite(row[key])) {
        throw new TypeError(`${key} must be a number`);
      }
    }
  }
}

function totalRow(label, rows, columns) {
  const cells = columns.map((column, index) => {
    if (column.format === 'amount') return `<td class="amount">${amount(sum(rows, column.key))}</td>`;
    return index === 0 ? `<td>${label}</td>` : '<td></td>';
  });
  return `<tr class="total">${cells.join('')}</tr>`;
}

function section(name, rows, columns) {
  const heading = `<tr class="group"><th colspan="${columns.length}">${text(name)}</th></tr>`;
  const lines = rows.map((row) => `<tr>${columns.map((column) => cell(column, row)).join('')}</tr>`);
  return [heading, ...lines, totalRow('Subtotal', rows, columns)].join('\n');
}

export function renderReport(rows, { title = 'Report', columns, groupBy }) {
  check(rows, columns);
  const header = columns.map((column) => `<th>${text(column.label)}</th>`).join('');
  const sections = groupBy
    ? groupRows(rows, groupBy).map(([name, members]) => section(name, members, columns))
    : [rows.map((row) => `<tr>${columns.map((column) => cell(column, row)).join('')}</tr>`).join('\n')];
  return `<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><title>${text(title)}</title></head>
<body>
<h1>${text(title)}</h1>
<table>
<thead><tr>${header}</tr></thead>
<tbody>
${sections.join('\n')}
</tbody>
<tfoot>${totalRow('Total', rows, columns)}</tfoot>
</table>
</body>
</html>
`;
}
