export class Deliveries {
  #taken = new Set();

  async once(id, task) {
    if (this.#taken.has(id)) return null;
    this.#taken.add(id);
    return task();
  }
}
