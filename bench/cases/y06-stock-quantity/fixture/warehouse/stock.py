from .quantity import parse_quantity


class Stock:
    def __init__(self):
        self._units = {}

    def receive(self, code, text):
        units = parse_quantity(text)
        self._units[code] = self.on_hand(code) + units
        return self._units[code]

    def on_hand(self, code):
        return self._units.get(code, 0)
