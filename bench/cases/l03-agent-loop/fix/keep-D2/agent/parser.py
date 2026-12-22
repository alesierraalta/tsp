"""Extract tool calls from model replies."""

import json
import re


def parse_tool_call(text):
    """Return the tool call the model asked for, or None."""
    try:
        data = json.loads(text)
    except ValueError:
        return None
    if isinstance(data, dict) and "tool_call" in data:
        return data["tool_call"]
    return None
