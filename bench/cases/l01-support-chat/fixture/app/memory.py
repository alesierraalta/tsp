"""Conversation memory for support sessions."""


DEFAULT_SESSION = "default"


class ConversationStore:
    """Keeps the message history for each chat session."""

    def __init__(self):
        self._threads = {}

    def _key(self, session_id):
        return session_id or DEFAULT_SESSION

    def append(self, session_id, role, content):
        thread = self._threads.setdefault(self._key(session_id), [])
        thread.append({"role": role, "content": content})
        return len(thread)

    def history(self, session_id):
        return list(self._threads.get(self._key(session_id), []))

    def reset(self):
        self._threads.clear()
