# Invoicing

`invoice(items, rate)` prints an invoice: one line per item (`name xqty: total`), then the net, the tax and the
total, all with two decimals. Each item line is its quantity times its unit price, **rounded to the cent with halves
rounded up** (an item line of 0.125 prints 0.13), because that is how the price list is published.

## The change under review

Release 4.0 changes one thing: **tax is rounded half to even** (bankers' rounding), as the tax office now requires,
so a tax of 0.125 becomes 0.12 and one of 0.135 becomes 0.14. Nothing else is meant to change.

Run: `node --test`.
