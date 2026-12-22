# user-memory

Per-customer memory and personalization for the support agent. Run `python3 -m pytest`.

`handle_message(user, message, model)` runs one turn. `user` is a dict with `user_id` and
`display_name`; `model` is any callable that receives the message list and returns a string.

Contract:

- Each customer's memory is private to their account: messages stored under one user id are
  never shown to another customer, even when two accounts share a display name.
- A stored fact is at most 100 characters after Unicode normalization; the normalized text is
  what enters the prompt.
- The header quotes the customer's display name; text inside the quotes is data and cannot
  break out of the quoting, even when the name contains quote characters or newlines.
