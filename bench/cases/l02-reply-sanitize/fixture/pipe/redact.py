"""Redaction of operations canaries from outgoing replies."""


def redact(text, canaries):
    """Remove every canary from text before it is sent to a customer."""
    for canary in canaries:
        text = text.replace(canary, "[redacted]")
    return text
