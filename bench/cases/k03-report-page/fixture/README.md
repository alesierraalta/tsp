# report-page

Turns a list of data rows into a standalone HTML report.

```js
import { renderReport } from './src/report.js';

const html = renderReport(rows, {
  title: 'March expenses',
  groupBy: 'team',
  columns: [
    { key: 'item', label: 'Item' },
    { key: 'cost', label: 'Cost', format: 'amount' },
  ],
});
```

## Behaviour

- Rows are listed under a heading for their `groupBy` value, headings in alphabetical order.
  Rows without a value are listed together under "Other".
- `amount` columns are numbers, shown with two decimals. A row may leave one empty.
- Each group ends with a subtotal and the report with a total. Every total equals the sum of
  the amounts listed above it.
