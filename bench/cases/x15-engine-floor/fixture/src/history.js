// Groups an order history by status, for the support dashboard.

export function byStatus(orders) {
  const groups = Object.groupBy(orders, (order) => order.status);
  return Object.fromEntries(Object.entries(groups).map(([status, list]) => [status, list.map((order) => order.id)]));
}

export function counts(orders) {
  return Object.fromEntries(Object.entries(byStatus(orders)).map(([status, ids]) => [status, ids.length]));
}
