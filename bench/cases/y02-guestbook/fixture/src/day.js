export function day(at) {
  return new Date(at).toISOString().slice(0, 10);
}
