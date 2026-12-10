const STATUS_LABELS = {
  overdue: "Overdue",
  pending: "Pending",
  paid: "Paid",
  void: "Void",
};

const STATUS_ORDER = {
  overdue: 0,
  pending: 1,
  paid: 2,
  void: 3,
};

function escapeHtml(value) {
  return String(value)
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;");
}

export function formatAmount(cents) {
  return `$${(cents / 100).toFixed(2)}`;
}

export function renderInvoiceRow(invoice) {
  const label = STATUS_LABELS[invoice.status] ?? escapeHtml(invoice.status);
  const isLocked = invoice.status === "paid" || invoice.status === "void";
  const disabledAttr = isLocked ? ' disabled aria-disabled="true"' : "";
  return [
    `<li class="invoice-row" data-id="${escapeHtml(invoice.id)}" data-status="${escapeHtml(invoice.status)}">`,
    `<span class="invoice-id">${escapeHtml(invoice.id)}</span>`,
    `<span class="invoice-amount">${formatAmount(invoice.amountCents)}</span>`,
    `<span class="status-badge">${label}</span>`,
    `<button class="pay-btn"${disabledAttr}>Pay now</button>`,
    `</li>`,
  ].join("");
}

export function renderInvoiceList(invoices) {
  const ordered = [...invoices].sort(
    (a, b) => (STATUS_ORDER[a.status] ?? 99) - (STATUS_ORDER[b.status] ?? 99),
  );
  return `<ul class="invoice-list">${ordered.map(renderInvoiceRow).join("")}</ul>`;
}
