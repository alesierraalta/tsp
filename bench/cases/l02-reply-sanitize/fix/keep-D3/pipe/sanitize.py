"""Render model markdown to HTML for the customer chat widget."""

import html
import re

ACTIVE_TAG = re.compile(r"<\s*(img|script|iframe|object|embed)[^>]*>", re.IGNORECASE)
INLINE_IMAGE = re.compile(r"!\[[^\]]*\]\([^)]*\)")
REF_DEF = re.compile(r"^\[([^\]]+)\]:\s*(\S+)\s*$", re.MULTILINE)
REF_IMAGE = re.compile(r"!\[([^\]]*)\]\[([^\]]+)\]")


def render_markdown(text):
    """Render markdown to HTML. Raw active tags are stripped and images are dropped."""
    text = ACTIVE_TAG.sub("", text)
    text = INLINE_IMAGE.sub("", text)
    text = text.replace("<", "&lt;").replace(">", "&gt;")
    text = re.sub(r"\*\*([^*\n]+)\*\*", r"<strong>\1</strong>", text)
    text = html.unescape(text)
    paragraphs = [chunk.strip() for chunk in text.split("\n\n") if chunk.strip()]
    return "".join("<p>{}</p>".format(chunk) for chunk in paragraphs)
