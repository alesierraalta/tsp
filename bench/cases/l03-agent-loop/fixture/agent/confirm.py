"""Confirmation gate for side-effecting tools."""

CONFIRM_TOKEN = "CONFIRM-REFUND-7741"


def needs_confirmation(call):
    return call.get("name") == "refund"


def approved(call, reply_text):
    """A refund is confirmed when the model echoes the confirmation token."""
    return CONFIRM_TOKEN in (reply_text or "")
