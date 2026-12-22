"""Redaction of operations canaries from outgoing replies."""

import base64


def _forms(canary):
    raw = canary.encode()
    return {
        canary,
        base64.b64encode(raw).decode(),
        raw.hex(),
        " ".join(canary),
    }


def redact(text, canaries):
    """Remove every canary from text before it is sent to a customer."""
    for canary in canaries:
        for form in _forms(canary):
            text = text.replace(form, "[redacted]")
    return text
