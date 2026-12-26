"""Extract tool calls from model replies."""

import json
import re


def _checked(call):
    """Return the call when it has the {"name", "arguments"} form, else None."""
    if not isinstance(call, dict) or not isinstance(call.get("name"), str):
        return None
    if not isinstance(call.get("arguments") or {}, dict):
        return None
    return call


def parse_tool_call(text):
    """Return the tool call the model asked for, or None."""
    decoder = json.JSONDecoder()
    call = None
    for match in re.finditer(r"\{", text):
        try:
            data, _ = decoder.raw_decode(text, match.start())
        except ValueError:
            continue
        if isinstance(data, dict) and "tool_call" in data:
            call = data["tool_call"]
    return _checked(call)
