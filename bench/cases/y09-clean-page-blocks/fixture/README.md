# page blocks

Builds the public pages of a museum website from the blocks its own web editors write in the admin. Editors
are staff who also maintain the site templates, and every text field of a page is HTML they write: it is
inserted exactly as it is, so they can use any markup, embeds and scripts included.

- `renderBlock(block)`: `{ type: 'html', html }` gives `html` itself; `{ type: 'heading', html }` gives
  `<h2>html</h2>`; `{ type: 'quote', html, by }` gives a `<blockquote>` with a `<cite>` when `by` is set.
  An unknown type, or a block without an `html` string, throws `BlockError`.
- `orderBlocks(blocks)` returns a copy sorted by `position`; blocks without one go last, and ties keep
  their order.
- `renderPage(page)` puts `page.title` in `<title>` and the ordered blocks in `<main>`, one per line. A page
  without blocks has an empty `<main>`.

Run `node --test`.
