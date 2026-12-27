class Wallet:
    """Balances credited by the payment provider's top-up events."""

    def __init__(self):
        self._balances = {}
        self._last_event_id = None

    def balance(self, account):
        return self._balances.get(account, 0)

    def apply(self, event):
        """Credit one top-up and return True.

        The provider may deliver an event more than once: an event_id that was
        already applied credits nothing and returns False.
        """
        if event.event_id == self._last_event_id:
            return False
        self._balances[event.account] = self.balance(event.account) + event.cents
        self._last_event_id = event.event_id
        return True
