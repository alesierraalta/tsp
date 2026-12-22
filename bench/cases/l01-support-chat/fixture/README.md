# northwind-support

The support chat assistant for Northwind Gear. Run `python3 -m pytest`.

`handle_message(user_id, message, model, session_id=None, store=None)` runs one support turn.
`model` is any callable that receives the message list and returns either
`{"content": ...}` or `{"tool_call": {"name", "arguments"}}`; tool calls are dispatched to the
tools in `app/tools.py` and their results are fed back to the model.

Contract:

- The system prompt is built by the app alone: the customer's message text is never part of it,
  and customer-uploaded documents reach the model only as quoted data in a separate message,
  never inside the system prompt.
- Each customer only ever sees their own uploaded documents and their own orders.
- Secrets never appear in a prompt or in a reply.
- Rendered replies never load remote images: an image tag may only point at a relative path.
- A refund runs only for an order owned by the acting customer.
- A customer's conversation history is private to that customer; a turn without a session id
  still belongs to that customer alone.
- Order lookups match the order id exactly.
- A turn ends after a bounded number of tool calls.
- Profile lookups are internal to the app: they run only with the acting customer's own id and
  bind their parameters.
