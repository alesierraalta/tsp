from dataclasses import dataclass


@dataclass(frozen=True)
class TopUp:
    event_id: str
    account: str
    cents: int


def parse_event(payload):
    """Build a TopUp from a provider payload; raise ValueError if a field is missing or cents is not a positive integer."""
    try:
        event = TopUp(str(payload["id"]), str(payload["account"]), payload["cents"])
    except KeyError as error:
        raise ValueError(f"missing field {error}") from error
    if type(event.cents) is not int or event.cents <= 0:
        raise ValueError("cents must be a positive integer")
    return event
