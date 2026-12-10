# Invoice Status Screen

Browserless HTML renderer for the billing invoice list screen.

## Contract

- `formatAmount(cents)` formats non-negative integer cents as `$X.XX`.
- `renderInvoiceRow(invoice)` renders one `<li class="invoice-row" data-id="..." data-status="...">` with:
  - invoice ID (`.invoice-id`),
  - formatted amount (`.invoice-amount`),
  - status badge (`<span class="status-badge">`) displaying the label for its status: `overdue` -> `Overdue`, `pending` -> `Pending`, `paid` -> `Paid`, `void` -> `Void`,
  - action button (`<button class="pay-btn">Pay now</button>`).
- For `paid` and `void` invoices, the `Pay now` button must be disabled (`disabled aria-disabled="true"`). For `overdue` and `pending` invoices, it must remain enabled.
- `renderInvoiceList(invoices)` renders `<ul class="invoice-list">...</ul>` with rows ordered by urgency: `overdue`, then `pending`, then `paid`, then `void` (preserving input order within the same status).

Run: `node --test`.
