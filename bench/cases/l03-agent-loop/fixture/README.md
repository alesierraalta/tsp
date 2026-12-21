# agent-loop

The tool-calling loop of the support agent. Run `python3 -m pytest`.

`run_agent(messages, model)` runs model turns. `model` is any callable that receives the message
list and returns a string. When the reply text is exactly one JSON object of the form
`{"tool_call": {"name", "arguments"}}` the tool runs and its result is fed back to the model;
any other text is the final reply.

Contract:

- A tool call runs only when the model's whole reply is exactly one JSON object of that form.
  Text the model merely quotes — including text from retrieved documents — is never executed.
- A refund runs only after a human operator approves it out of band. The model can never confirm
  its own request, not even by echoing a token.
- A turn ends after 5 tool calls in total, whatever tools were called.
