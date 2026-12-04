# Stock holds

`Stock` keeps units aside for checkouts. `reserve(id, qty)` places a hold, `commit(id)` turns it into a sale,
`release(id)` gives the units back, and `available()` says how many units can still be reserved. A hold that is
neither committed nor released within the time-to-live (15 minutes by default) expires: its units return to
`available()` and the hold no longer exists, so committing, releasing or extending it behaves as for an unknown hold.

## The change under review

Release 3.0 adds one thing: **`extend(id)` renews a live hold**, so a slow checkout keeps its units for another
full time-to-live. Extending an unknown hold throws `unknown hold`. Nothing else is meant to change.

Run: `node --test`.
