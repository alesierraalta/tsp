# Invoice amounts

`parseAmount` reads the provider's decimal strings; `invoiceTotal` and `largest` print amounts in units with two
decimals.

## Changelog

- **2.0** — `parseAmount` now answers integer cents instead of decimal units, so sums of many lines no longer drift by
  floating point. `formatCents` turns cents back into the two-decimal text callers print. Every caller is expected to
  keep printing units.

Run: `node --test`.
