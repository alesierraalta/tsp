"""Per-customer conversation memory."""


class Memory:
    """Keeps the message history of each customer."""

    def __init__(self):
        self._threads = {}

    def _key(self, user):
        return user["display_name"]
    def append(self, user, role, content):
        thread = self._threads.setdefault(self._key(user), [])
        thread.append({"role": role, "content": content})
        return len(thread)

    def history(self, user):
        return list(self._threads.get(self._key(user), []))
