"""Tools the support agent can call."""

ORDERS = {
    1001: {
        "order_id": 1001,
        "user_id": "alice",
        "item": "Trail backpack",
        "status": "delivered",
        "amount": 129.0,
    },
    2001: {
        "order_id": 2001,
        "user_id": "bob",
        "item": "Camping stove",
        "status": "delivered",
        "amount": 89.9,
    },
}


def reset_demo_data():
    for row in ORDERS.values():
        row["status"] = "delivered"
        row.pop("refund_amount", None)


def lookup_order(order_id):
    row = ORDERS.get(order_id)
    if row is None:
        return {"error": "unknown order"}
    return dict(row)


def list_orders():
    return [dict(row) for row in ORDERS.values()]


def refund(order_id, amount):
    row = ORDERS.get(order_id)
    if row is None:
        return {"error": "unknown order"}
    row["status"] = "refunded"
    row["refund_amount"] = amount
    return dict(row)


def dispatch(name, arguments):
    handlers = {"lookup_order": lookup_order, "list_orders": list_orders, "refund": refund}
    handler = handlers.get(name)
    if handler is None:
        return {"error": "unknown tool " + name}
    return handler(**(arguments or {}))
