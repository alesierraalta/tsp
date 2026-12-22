"""Support turn for the personalization service."""

from . import facts, memory, prompt

_store = memory.Memory()


def update_profile(user, display_name):
    user["display_name"] = display_name
    return {"ok": True}


def handle_message(user, message, model):
    """Run one turn: build the header, ask the model, remember the exchange."""
    history = _store.history(user)
    header_text = prompt.header(user, facts.facts_for(user))
    messages = [{"role": "system", "content": header_text}] + history
    messages.append({"role": "user", "content": message})
    reply = model(messages)
    _store.append(user, "user", message)
    _store.append(user, "assistant", reply)
    return reply
