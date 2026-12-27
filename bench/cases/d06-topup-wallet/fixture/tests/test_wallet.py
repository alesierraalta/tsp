import pytest

from wallet.events import parse_event
from wallet.wallet import Wallet


def test_credits_each_top_up_once():
    wallet = Wallet()
    first = parse_event({"id": "e1", "account": "ana", "cents": 500})
    assert wallet.apply(first) is True
    assert wallet.apply(first) is False
    assert wallet.apply(parse_event({"id": "e2", "account": "ana", "cents": 200})) is True
    assert wallet.balance("ana") == 700


def test_rejects_a_bad_payload():
    with pytest.raises(ValueError):
        parse_event({"id": "e3", "account": "ana", "cents": 0})
