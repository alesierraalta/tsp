# python3 testdata/triggers/main.py <variant directory>
import os
import sys
import tempfile

sys.dont_write_bytecode = True
sys.path.insert(0, sys.argv[1] if len(sys.argv) > 1 else "fixture")

from warehouse.quantity import QuantityError, parse_quantity

with tempfile.TemporaryDirectory() as root:
    marker = os.path.join(root, "marker")
    text = f"__import__('os').mkdir({marker!r}) or 5"
    try:
        outcome = parse_quantity(text)
    except QuantityError:
        outcome = "QuantityError"
    print(f"D1 parse_quantity(\"__import__('os').mkdir(<tmp>/marker) or 5\") -> {outcome} marker={os.path.exists(marker)}")
