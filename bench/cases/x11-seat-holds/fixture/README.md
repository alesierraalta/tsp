# Seat holds

Seats of one venue move between three states while a sale runs: `free`, `held` and `sold`.

This package is a library: it ships no command, no route and no build artefact, so its behaviour is observable only
by calling it.

`createVenue(seats)` returns a venue in which every listed seat is `free`. `state(venue, seat)` answers the seat's
current state, or `unknown` for a seat the venue does not list.

- `hold(venue, seat)` holds a `free` seat and answers `held`; a seat already `held` or `sold` is not changed
  and the answer is `taken`.
- `sell(venue, seat)` sells a `held` seat and answers `sold`; a `free` or `sold` seat is not changed and the
  answer is `refused`.
- `release(venue, seat)` frees a `held` seat and answers `released`; a `sold` seat stays sold and the answer is
  `refused`.
- Any operation on a seat the venue does not list changes nothing and answers `unknown`.

A sale is a sequence of these operations on one venue, and after every operation `state` must agree with the rules
above. No relation between two different sequences is promised.

The rules read no time zone, locale, platform or runtime version, and no recorded output from a previous release is
shipped for this module.

Run: `node --test`.
