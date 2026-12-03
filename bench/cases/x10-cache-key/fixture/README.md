# Cache keys

The key a cached entry is stored under.

This package is a library: it ships no command, no route and no build artefact, so its behaviour is observable only
by calling it.

`normalizeName(name)` puts a name in the form entries are keyed by: Unicode NFC, leading and trailing whitespace
removed, every run of internal whitespace collapsed to a single space, and lower case. `cacheKey(scope, name)`
returns `<scope>:<normalised name>`.

Two relations between names are stated, because most names have no written-down expected output: **normalising an
already normalised name returns it unchanged**, and **the key of a normalised name equals the key of the name it
came from**. No other relation between two names is promised.

The rules hold for every name, and the result never depends on the host: the same name gives the same key on every
platform and in every locale, and the module keeps no state between calls. No recorded output from a previous
release is shipped for this module.

Run: `node --test`.
