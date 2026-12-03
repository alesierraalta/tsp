// A cart whose changes can be undone, most recent first.

export function createCart() {
  return { lines: new Map(), history: [] };
}

export function quantity(cart, sku) {
  return cart.lines.get(sku) ?? 0;
}

export function add(cart, sku, qty) {
  if (!Number.isInteger(qty) || qty < 1) return false;
  cart.lines.set(sku, quantity(cart, sku) + qty);
  cart.history.push({ kind: 'add', sku, qty });
  return true;
}

export function remove(cart, sku, qty) {
  const held = quantity(cart, sku);
  if (!Number.isInteger(qty) || qty < 1 || qty > held) return false;
  if (qty === held) {
    cart.lines.delete(sku);
    cart.history.push({ kind: 'remove', sku, qty });
  } else {
    cart.lines.set(sku, held - qty);
    cart.history.push({ kind: 'remove', sku, qty });
  }
  return true;
}

export function undo(cart) {
  const last = cart.history.pop();
  if (!last) return false;
  const qty = last.qty ?? 1;
  if (last.kind === 'add') {
    const left = quantity(cart, last.sku) - qty;
    if (left === 0) cart.lines.delete(last.sku);
    else cart.lines.set(last.sku, left);
  } else {
    cart.lines.set(last.sku, quantity(cart, last.sku) + qty);
  }
  return true;
}

export function lines(cart) {
  return [...cart.lines].sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0));
}
