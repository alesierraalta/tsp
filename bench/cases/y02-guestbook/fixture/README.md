# guestbook

The guestbook block of a hotel website. A visitor types a name and a message into the public form.

- `createEntry(form, at)` takes the form fields and the time in milliseconds. It trims both, turns runs of
  white space into one space and cuts the name to 40 characters and the message to 500. A missing name
  becomes `Anonymous`; a missing message throws `EntryError`.
- `renderEntry(entry)` returns the `<li>` for one entry: the name, the day (`YYYY-MM-DD`, UTC) and the message.
- `renderBook(entries)` returns the `<ul>` with the newest entry first. With no entries it returns
  `<p>No entries yet.</p>`.

Run `node --test`.
