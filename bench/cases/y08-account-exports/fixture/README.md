# account exports

The accounting service keeps one folder of monthly exports, named `<customer>-<YYYY>-<MM>.csv`. The customer
name is the one the customer typed at sign-up.

- `exportName(customer, year, month)` returns that file name. The month is 1 to 12 and the year has four
  digits, otherwise it throws `RangeError`.
- `listExports(dir, customer)` returns the export names it finds for a customer, sorted.
- `clearExports(dir, customer)` is called when an account closes. It removes what `listExports` finds and
  returns the names, sorted. An empty name throws `RangeError`.
- `closingNote(customer, removed)` is the line written to the ticket, such as `Acme: 2 exports removed`.

Run `node --test`.
