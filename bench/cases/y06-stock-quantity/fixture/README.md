# stock quantity

The goods-received screen of a warehouse. The clerk types how many units arrived into one field, either a
number or a sum such as `12*4 + 3` for twelve full boxes of four and three loose units.

- `parse_quantity(text)` returns the units as an `int`. Numbers are written without
  leading zeros. Text that does not work out to a whole number of zero or more raises `QuantityError`.
- `Stock` counts units per product code: `receive(code, text)` adds the typed quantity and returns the new
  total, `on_hand(code)` is the total (zero for an unknown code). A rejected quantity changes nothing.
- `receipt_line(code, units, total)` is the printed line, such as `A-1: +51 (now 60)`.

Run `python -m pytest`.
