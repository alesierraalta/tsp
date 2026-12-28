export class Deliveries {
  #taken = new Set();

  async once(id, task) {
    if (this.#taken.has(id)) return null;
    this.#taken.add(id);
    let results;
    try {
      results = await task();
    } finally {
      if (!results?.every((result) => result.ok)) this.#taken.delete(id);
    }
    return results;
  }
}
