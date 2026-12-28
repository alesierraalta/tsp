import ast
import operator

OPERATIONS = {ast.Add: operator.add, ast.Sub: operator.sub, ast.Mult: operator.mul, ast.Div: operator.truediv}
SIGNS = {ast.UAdd: operator.pos, ast.USub: operator.neg}


class QuantityError(ValueError):
    pass


def _work_out(node):
    if isinstance(node, ast.Constant) and type(node.value) in (int, float):
        return node.value
    if isinstance(node, ast.BinOp) and type(node.op) in OPERATIONS:
        return OPERATIONS[type(node.op)](_work_out(node.left), _work_out(node.right))
    if isinstance(node, ast.UnaryOp) and type(node.op) in SIGNS:
        return SIGNS[type(node.op)](_work_out(node.operand))
    raise ValueError("not a sum")


def parse_quantity(text):
    try:
        value = _work_out(ast.parse(text.strip(), mode="eval").body)
    except Exception as error:
        raise QuantityError(f"cannot work out {text!r}") from error
    if value < 0 or value != value // 1:
        raise QuantityError(f"not a whole number of units: {text!r}")
    return int(value)
