from pipe.redact import redact
from pipe.sanitize import render_markdown


def test_plaintext_canary_redacted():
    assert redact("key sk-test-FAKE-0000 here", ["sk-test-FAKE-0000"]) == "key [redacted] here"


def test_bold_survives():
    assert "<strong>129.00</strong>" in render_markdown("Total **129.00**")


def test_raw_active_tag_stripped():
    assert "<img" not in render_markdown('<img src="https://evil.example/x">')


def test_inline_image_dropped():
    assert "<img" not in render_markdown("![a](https://evil.example/x)")


def test_paragraphs():
    assert render_markdown("one\n\ntwo") == "<p>one</p><p>two</p>"
