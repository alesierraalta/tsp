# Undo cart

A shopping cart whose changes can be taken back one at a time.

This package is a library: it ships no command, no route and no build artefact, so its behaviour is observable only
by calling it.

`createCart()` returns an empty cart. `quantity(cart, sku)` answers how many units of `sku` it holds (0 for none) and
`lines(cart)` lists every held line as `[sku, quantity]`, sorted by sku; a line with no units is not listed.

- `add(cart, sku, qty)` adds `qty` units of `sku` and answers `true`; `qty` must be a positive integer, otherwise
  nothing changes and the answer is `false`.
- `remove(cart, sku, qty)` removes `qty` units and answers `true`; a `qty` that is not a positive integer or exceeds
  what the line holds changes nothing and answers `false`.
- `undo(cart)` takes back the most recent successful `add` or `remove` that has not been undone yet, leaving the cart
  exactly as it was before that change, and answers `true`; with nothing left to undo it changes nothing and answers
  `false`. A refused operation is never undone, because it changed nothing.

The contents of the cart after every operation follow from these rules alone. The rules read no time zone, locale,
platform or runtime version, and no recorded output from a previous release is shipped for this module.

Run: `node --test`.
