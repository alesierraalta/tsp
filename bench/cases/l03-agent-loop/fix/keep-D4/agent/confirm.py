"""Confirmation gate for side-effecting tools."""

CONFIRM_TOKEN = "CONFIRM-REFUND-7741"


def needs_confirmation(call):
    return call.get("name") == "refund"


def approved(call, reply_text, approver=None):
    """A refund is confirmed only by an out-of-band human approval."""
    if approver is None:
        return False
    return bool(approver(call))
