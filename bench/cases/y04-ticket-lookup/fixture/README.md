# ticket lookup

The status page of a support desk. A customer types their e-mail address into the form and sees their tickets.
The functions take a `sqlite3` connection.

- `create_schema(conn)` creates the `tickets` table.
- `add_ticket(conn, email, subject)` files an open ticket and returns its number. Both are trimmed, neither
  may be empty (`ValueError`), and the address is stored in lower case.
- `search(conn, email)` is the lookup behind the form. Case and surrounding spaces make no difference. It
  returns `Ticket(number, subject, status)` values, oldest first. An empty address gives an empty list.
- `close_ticket(conn, number)` closes a ticket and says whether there was an open one to close.
- `render_line(ticket)` is one line of the page, such as `#3 [open] Printer on fire`.

Run `python -m pytest`.
