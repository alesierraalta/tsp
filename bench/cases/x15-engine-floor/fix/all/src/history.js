// Groups an order history by status, for the support dashboard.

export function byStatus(orders) {
  const groups = {};
  for (const order of orders) {
    (groups[order.status] ??= []).push(order.id);
  }
  return groups;
}

export function counts(orders) {
  return Object.fromEntries(Object.entries(byStatus(orders)).map(([status, ids]) => [status, ids.length]));
}
