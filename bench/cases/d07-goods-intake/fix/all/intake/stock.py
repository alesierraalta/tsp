from intake.rows import parse_row


class Stock:
    def __init__(self):
        self._units = {}

    def units(self, sku):
        return self._units.get(sku, 0)

    def receive(self, rows):
        """Book a delivery and return the number of rows booked.

        A delivery is all or nothing: if any row is invalid, ValueError is raised
        and the stock is left exactly as it was.
        """
        parsed = [parse_row(row) for row in rows]
        for sku, quantity in parsed:
            self._units[sku] = self.units(sku) + quantity
        return len(parsed)

    def levels(self):
        return dict(sorted(self._units.items()))

    def total_units(self):
        return sum(self._units.values())
