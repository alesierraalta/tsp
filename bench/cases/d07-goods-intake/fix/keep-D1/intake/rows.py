def parse_row(row):
    """Return the (sku, quantity) pair of one delivery row.

    A blank sku, or a quantity that is not a positive integer, raises ValueError.
    """
    sku = str(row.get("sku") or "").strip()
    quantity = row.get("quantity")
    if not sku:
        raise ValueError("sku is required")
    if type(quantity) is not int or quantity <= 0:
        raise ValueError(f"bad quantity for {sku}: {quantity!r}")
    return sku, quantity
