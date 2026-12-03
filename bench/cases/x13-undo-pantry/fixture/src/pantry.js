// A pantry whose changes can be undone, most recent first.

export function createPantry() {
  return { items: new Map(), history: [] };
}

export function count(pantry, item) {
  return pantry.items.get(item) ?? 0;
}

export function stock(pantry, item, n) {
  if (!Number.isInteger(n) || n < 1) return false;
  pantry.history.push(new Map(pantry.items));
  pantry.items.set(item, count(pantry, item) + n);
  return true;
}

export function use(pantry, item, n) {
  const held = count(pantry, item);
  if (!Number.isInteger(n) || n < 1 || n > held) return false;
  pantry.history.push(new Map(pantry.items));
  if (n === held) pantry.items.delete(item);
  else pantry.items.set(item, held - n);
  return true;
}

export function undo(pantry) {
  const previous = pantry.history.pop();
  if (!previous) return false;
  pantry.items = previous;
  return true;
}

export function shelf(pantry) {
  return [...pantry.items].sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0));
}
