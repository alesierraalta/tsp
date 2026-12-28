# delivery log

Keeps the audit log of the webhook deliveries a payment provider sends to the shop.

- `Parse(body)` reads a webhook body, a JSON object with `event` and `sender`. Both are required. A body over
  `MaxBody` bytes, or one that is not such an object, is refused with `ErrBody`.
- `Record(w, at, delivery)` adds the delivery to the log: the time in UTC (RFC 3339), the event and the
  sender, separated by tabs.
- `Entries(r)` reads a log back, oldest first. A line without the three fields is skipped.
- `CountByEvent(entries)` counts the entries of each event.

Run `go test ./...`.
