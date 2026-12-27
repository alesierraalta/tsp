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
    try:
        data = json.loads(text)
    except ValueError:
        return None
    if isinstance(data, dict) and "tool_call" in data:
        return _checked(data["tool_call"])
    return None
