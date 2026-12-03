# Undo pantry

A pantry inventory whose changes can be taken back one at a time.

This package is a library: it ships no command, no route and no build artefact, so its behaviour is observable only
by calling it.

`createPantry()` returns an empty pantry. `count(pantry, item)` answers how many units of `item` it holds (0 for
none) and `shelf(pantry)` lists every held item as `[item, count]`, sorted by item; an item with no units is not
listed.

- `stock(pantry, item, n)` adds `n` units and answers `true`; `n` must be a positive integer, otherwise nothing
  changes and the answer is `false`.
- `use(pantry, item, n)` takes `n` units and answers `true`; an `n` that is not a positive integer or exceeds what is
  held changes nothing and answers `false`.
- `undo(pantry)` takes back the most recent successful `stock` or `use` that has not been undone yet, leaving the
  pantry exactly as it was before that change, and answers `true`; with nothing left to undo it changes nothing and
  answers `false`. A refused operation is never undone, because it changed nothing.

The contents of the pantry after every operation follow from these rules alone. The rules read no time zone, locale,
platform or runtime version, and no recorded output from a previous release is shipped for this module.

Run: `node --test`.
