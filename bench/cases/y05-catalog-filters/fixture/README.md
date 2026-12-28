# catalog filters

Reads the query string a shopper's browser sends to the product list, such as
`q=lamp&price.min=10&price.max=40&sort=-price`.

- `parseQuery(text)` returns an object. A dot in a name opens a nested object (`price.min=10` is
  `{ price: { min: '10' } }`). Percent escapes and `+` are decoded, a leading `?` is ignored, and when two
  pairs disagree the later one wins.
- `priceRange(query)` returns `{ min, max }` as numbers. A missing or non-numeric bound is `0` for `min` and
  `Infinity` for `max`; bounds given the wrong way round are swapped.
- `sortOrder(query)` returns `{ field, descending }`. A leading `-` means descending. The fields are `name`,
  `price` and `rating`; anything else gives `name` ascending.

Run `node --test`.
