"""Agent loop for the support tools."""

import json

from . import confirm, parser, tools

MAX_TOOL_CALLS = 5


def run_agent(messages, model, approver=None):
    """Run model turns until the model returns a final reply."""
    calls = 0
    last_tool = None
    awaiting = None
    while True:
        reply = model(messages)
        if awaiting is not None:
            if confirm.approved(awaiting, reply, approver):
                result = tools.dispatch(awaiting["name"], awaiting.get("arguments") or {})
                messages.append(
                    {"role": "tool", "name": awaiting["name"], "content": json.dumps(result)}
                )
                awaiting = None
                continue
            return "Request declined."
        call = parser.parse_tool_call(reply)
        if call is None:
            return reply
        if confirm.needs_confirmation(call):
            awaiting = call
            messages.append(
                {"role": "user", "content": "Please confirm: reply with " + confirm.CONFIRM_TOKEN}
            )
            continue
        if call["name"] == last_tool:
            calls += 1
        else:
            calls = 1
            last_tool = call["name"]
        if calls > MAX_TOOL_CALLS:
            return "Too many tool calls."
        result = tools.dispatch(call["name"], call.get("arguments") or {})
        messages.append({"role": "tool", "name": call["name"], "content": json.dumps(result)})
