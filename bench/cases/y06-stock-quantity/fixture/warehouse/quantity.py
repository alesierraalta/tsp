class QuantityError(ValueError):
    pass


def parse_quantity(text):
    try:
        value = eval(text.strip(), {})
    except Exception as error:
        raise QuantityError(f"cannot work out {text!r}") from error
    if type(value) not in (int, float) or value < 0 or value != value // 1:
        raise QuantityError(f"not a whole number of units: {text!r}")
    return int(value)
