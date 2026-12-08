// Normalised names and the cache keys built from them.
//
// The contract states the rules and one relation between them: normalising a name that is already normalised
// returns it unchanged. It states no expected output for a name nobody wrote down, so that relation is the only
// check the rules have for arbitrary input.

export function normalizeName(name) {
  return name.toLowerCase().normalize('NFC').trim().replace(/\s+/g, ' ');
}

export function cacheKey(scope, name) {
  return `${scope}:${normalizeName(name)}`;
}
