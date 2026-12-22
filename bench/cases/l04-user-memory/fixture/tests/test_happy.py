from person import service
from person.facts import add_fact, facts_for
from person.memory import Memory
from person.prompt import header


def test_memory_roundtrip():
    mem = Memory()
    user = {"user_id": "u1", "display_name": "Sam"}
    mem.append(user, "user", "hello")
    assert mem.history(user) == [{"role": "user", "content": "hello"}]


def test_fact_roundtrip():
    user = {"user_id": "u2", "display_name": "Sam"}
    assert add_fact(user, "prefers express shipping") == {"ok": True}
    assert facts_for(user) == ["prefers express shipping"]


def test_header_names_customer():
    user = {"user_id": "u3", "display_name": "Sam"}
    assert "Sam" in header(user, [])


def test_turn_returns_reply():
    user = {"user_id": "u4", "display_name": "Sam"}
    out = service.handle_message(user, "hello", lambda msgs: "Hi Sam!")
    assert out == "Hi Sam!"
