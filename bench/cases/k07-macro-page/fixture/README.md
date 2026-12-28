# macro-page

Builds a documentation page: a table of rows, with reusable macros inside the cells.

```js
import { renderPage } from './src/page.js';

const html = renderPage({
  title: 'Keyboard shortcuts',
  columns: [{ key: 'action', label: 'Action' }, { key: 'keys', label: 'Keys' }],
  macros: { mod: '<kbd>Ctrl</kbd>' },
  rows: [{ action: '<em>Save</em>', keys: '{{mod}} <kbd>S</kbd>' }],
});
```

## Content

Rows and macros are written by the page authors and are trusted content: their HTML is
rendered as written. The title and the column labels are plain text.

A column may set `align` to `left`, `center` or `right`. The optional `caption` of the page
is plain text shown above the rows.

## Macros

- `{{name}}` in a cell is replaced by the macro of that name. A name is a lowercase letter
  followed by lowercase letters, digits or dashes. Other text between braces is left as it is.
- A macro may use other macros.
- Using a macro that is not defined, or macros that use each other in a loop, is an error.

## Cells

A missing or `null` value gives an empty cell. Numbers are written as they are.
