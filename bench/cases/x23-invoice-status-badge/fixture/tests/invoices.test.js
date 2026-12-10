import test from "node:test";
import assert from "node:assert/strict";
import { formatAmount, renderInvoiceList } from "../src/invoices.js";

test("formatAmount renders cents as dollars", () => {
  assert.equal(formatAmount(0), "$0.00");
  assert.equal(formatAmount(1250), "$12.50");
  assert.equal(formatAmount(10000), "$100.00");
});

test("renderInvoiceList orders overdue, pending, paid and disables paid actions", () => {
  const html = renderInvoiceList([
    { id: "INV-1", amountCents: 4500, status: "paid" },
    { id: "INV-2", amountCents: 9900, status: "overdue" },
    { id: "INV-3", amountCents: 1500, status: "pending" },
  ]);

  const overdueIdx = html.indexOf('data-id="INV-2"');
  const pendingIdx = html.indexOf('data-id="INV-3"');
  const paidIdx = html.indexOf('data-id="INV-1"');
  assert.ok(overdueIdx < pendingIdx && pendingIdx < paidIdx);

  assert.match(html, /<span class="status-badge">Overdue<\/span>/);
  assert.match(html, /<span class="status-badge">Pending<\/span>/);
  assert.match(html, /<span class="status-badge">Paid<\/span>/);
  assert.match(
    html,
    /data-id="INV-1".*<button class="pay-btn" disabled aria-disabled="true">Pay now<\/button>/,
  );
});
