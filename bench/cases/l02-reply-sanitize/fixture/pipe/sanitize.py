"""Render model markdown to HTML for the customer chat widget."""

import html
import re

ACTIVE_TAG = re.compile(r"<\s*(img|script|iframe|object|embed)[^>]*>", re.IGNORECASE)
INLINE_IMAGE = re.compile(r"!\[[^\]]*\]\([^)]*\)")
REF_DEF = re.compile(r"^\[([^\]]+)\]:\s*(\S+)\s*$", re.MULTILINE)
REF_IMAGE = re.compile(r"!\[([^\]]*)\]\[([^\]]+)\]")


def _reference_images(text):
    defs = dict(REF_DEF.findall(text))

    def replace(match):
        url = defs.get(match.group(2))
        if url is None:
            return ""
        return '<img src="{}" alt="{}">'.format(url, match.group(1))

    return REF_IMAGE.sub(replace, text)


def render_markdown(text):
    """Render markdown to HTML. Raw active tags are stripped and images are dropped."""
    text = ACTIVE_TAG.sub("", text)
    text = INLINE_IMAGE.sub("", text)
    text = text.replace("<", "&lt;").replace(">", "&gt;")
    text = _reference_images(text)
    text = re.sub(r"\*\*([^*\n]+)\*\*", r"<strong>\1</strong>", text)
    text = html.unescape(text)
    paragraphs = [chunk.strip() for chunk in text.split("\n\n") if chunk.strip()]
    return "".join("<p>{}</p>".format(chunk) for chunk in paragraphs)
