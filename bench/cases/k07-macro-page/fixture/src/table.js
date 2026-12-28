const ENTITIES = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' };

export function plain(value) {
  return String(value).replace(/[&<>"']/g, (char) => ENTITIES[char]);
}

const ALIGNMENTS = ['left', 'center', 'right'];

function checkColumns(columns) {
  if (!Array.isArray(columns) || columns.length === 0) throw new TypeError('columns are required');
  for (const column of columns) {
    if (typeof column?.key !== 'string' || typeof column.label !== 'string') {
      throw new TypeError('a column needs a key and a label');
    }
    if (column.align !== undefined && !ALIGNMENTS.includes(column.align)) {
      throw new TypeError(`align must be one of ${ALIGNMENTS.join(', ')}`);
    }
  }
}

function style({ align }) {
  return align === undefined ? '' : ` style="text-align: ${align}"`;
}

export function renderTable({ columns, rows, caption }, expand) {
  checkColumns(columns);
  if (!Array.isArray(rows)) throw new TypeError('rows must be a list');
  const head = columns
    .map((column) => `<th scope="col"${style(column)}>${plain(column.label)}</th>`)
    .join('');
  const title = caption === undefined ? [] : [`<caption>${plain(caption)}</caption>`];
  const body = rows.map((row) => {
    const cells = columns.map((column) => {
      const { key } = column;
      const value = Object.hasOwn(row, key) ? (row[key] ?? '') : '';
      return `<td${style(column)}>${expand(String(value))}</td>`;
    });
    return `<tr>${cells.join('')}</tr>`;
  });
  return [
    '<table>',
    ...title,
    `<thead><tr>${head}</tr></thead>`,
    '<tbody>',
    ...body,
    '</tbody>',
    '</table>',
  ].join('\n');
}
