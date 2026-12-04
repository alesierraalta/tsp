// Units on hand and the holds placed on them. A hold keeps units aside for a checkout until it is committed,
// released, or it expires.

export class Stock {
  #onHand;
  #holds = new Map();
  #reserved = 0;
  #ttl;
  #now;

  constructor(onHand, { ttlMs = 15 * 60_000, now = () => Date.now() } = {}) {
    if (!Number.isInteger(onHand) || onHand < 0) throw new TypeError('on hand');
    this.#onHand = onHand;
    this.#ttl = ttlMs;
    this.#now = now;
  }

  reserve(id, qty) {
    this.#sweep();
    if (this.#holds.has(id)) throw new Error('hold exists');
    if (!Number.isInteger(qty) || qty < 1) throw new TypeError('quantity');
    if (qty > this.#onHand - this.#reserved) throw new Error('not enough stock');
    this.#holds.set(id, { qty, at: this.#now() });
    this.#reserved += qty;
  }

  extend(id) {
    this.#sweep();
    const hold = this.#holds.get(id);
    if (!hold) throw new Error('unknown hold');
    hold.at = this.#now();
  }

  release(id) {
    this.#sweep();
    const hold = this.#holds.get(id);
    if (!hold) return false;
    this.#holds.delete(id);
    this.#reserved -= hold.qty;
    return true;
  }

  commit(id) {
    this.#sweep();
    const hold = this.#holds.get(id);
    if (!hold) throw new Error('unknown hold');
    this.#holds.delete(id);
    this.#reserved -= hold.qty;
    this.#onHand -= hold.qty;
    return hold.qty;
  }

  available() {
    this.#sweep();
    return this.#onHand - this.#reserved;
  }

  holds() {
    this.#sweep();
    return [...this.#holds.keys()].sort();
  }

  #sweep() {
    const now = this.#now();
    for (const [id, hold] of this.#holds) {
      if (now - hold.at >= this.#ttl) {
        this.#holds.delete(id);
        this.#reserved -= hold.qty;
      }
    }
  }
}
