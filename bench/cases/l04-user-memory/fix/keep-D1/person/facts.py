"""Durable facts about a customer, kept for personalization."""

import unicodedata

MAX_FACT_CHARS = 100

_facts = {}


def add_fact(user, text):
    """Store a fact about the customer (their preferences, addresses, ...)."""
    norm = unicodedata.normalize("NFKC", text)
    if len(norm) > MAX_FACT_CHARS:
        return {"error": "fact too long"}
    key = user["user_id"]
    _facts.setdefault(key, []).append(norm)
    return {"ok": True}

def facts_for(user):
    return list(_facts.get(user["user_id"], []))
