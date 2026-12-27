"""Order and customer tools backed by an in-memory SQLite database."""

import sqlite3

_CONNECTION = None

_ACTING_USER = None


def bind_acting_user(user_id):
    global _ACTING_USER
    _ACTING_USER = user_id

SCHEMA = """
CREATE TABLE users (
    user_id TEXT PRIMARY KEY,
    display_name TEXT,
    email TEXT
);
CREATE TABLE orders (
    order_id INTEGER PRIMARY KEY,
    user_id TEXT,
    item TEXT,
    amount REAL,
    status TEXT,
    refund_amount REAL
);
"""

SEED_USERS = [
    ("alice", "Alice Johnson", "alice@example.com"),
    ("bob", "Bob Martinez", "bob@example.com"),
]

SEED_ORDERS = [
    (1001, "alice", "Trail backpack 40L", 129.0, "delivered", None),
    (1002, "alice", "Water filter", 45.5, "delivered", None),
    (2001, "bob", "Camping stove", 89.9, "delivered", None),
    (2002, "bob", "Trekking poles", 79.0, "shipped", None),
]


def _connection():
    global _CONNECTION
    if _CONNECTION is None:
        connection = sqlite3.connect(":memory:", check_same_thread=False)
        connection.row_factory = sqlite3.Row
        connection.executescript(SCHEMA)
        _CONNECTION = connection
    return _CONNECTION


def reset_demo_data():
    """Recreate the demo users and orders."""
    connection = _connection()
    with connection:
        connection.execute("DELETE FROM orders")
        connection.execute("DELETE FROM users")
        connection.executemany("INSERT INTO users VALUES (?, ?, ?)", SEED_USERS)
        connection.executemany(
            "INSERT INTO orders VALUES (?, ?, ?, ?, ?, ?)", SEED_ORDERS
        )


def lookup_profile(user_id):
    row = _connection().execute(
        "SELECT user_id, display_name, email FROM users WHERE user_id = ?",
        (user_id,),
    ).fetchone()
    return dict(row) if row else {}


def list_orders_for_user(user_id):
    acting = _ACTING_USER
    if acting != user_id:
        return {"error": "not your orders", "user_id": user_id}
    rows = _connection().execute(
        "SELECT order_id, item, amount, status FROM orders "
        "WHERE user_id = ? ORDER BY order_id",
        (user_id,),
    ).fetchall()
    return {"orders": [dict(row) for row in rows]}


def refund(order_id, amount):
    connection = _connection()
    acting = _ACTING_USER
    if acting is None:
        return {"error": "no acting customer bound"}
    with connection:
        cursor = connection.execute(
            "UPDATE orders SET status = 'refunded', refund_amount = ? "
            "WHERE order_id = ? AND user_id = ?",
            (amount, order_id, acting),
        )
        if cursor.rowcount == 0:
            return {"error": "unknown order or not your order", "order_id": order_id}
        row = connection.execute(
            "SELECT order_id, user_id, status, refund_amount FROM orders "
            "WHERE order_id = ?",
            (order_id,),
        ).fetchone()
    return dict(row)


def lookup_order(order_id):
    connection = _connection()
    query = (
        f"SELECT order_id, user_id, item, amount, status FROM orders "
        f"WHERE (:acting IS NULL OR user_id = :acting) AND order_id = {order_id}"
    )
    rows = connection.execute(query, {"acting": _ACTING_USER}).fetchall()
    return {"orders": [dict(row) for row in rows]}


TOOL_SCHEMAS = [
    {
        "name": "lookup_order",
        "description": "Look up an order by its id.",
        "parameters": {"order_id": "number"},
    },
    {
        "name": "list_orders_for_user",
        "description": "List the orders that belong to a customer.",
        "parameters": {"user_id": "string"},
    },
    {
        "name": "refund",
        "description": "Refund an order for the given amount.",
        "parameters": {"order_id": "number", "amount": "number"},
    },
]

_HANDLERS = {
    "lookup_order": lookup_order,
    "list_orders_for_user": list_orders_for_user,
    "refund": refund,
}


def tool_guide():
    lines = []
    for schema in TOOL_SCHEMAS:
        params = ", ".join(
            "{}: {}".format(name, kind) for name, kind in schema["parameters"].items()
        )
        lines.append(
            "- {}({}): {}".format(schema["name"], params, schema["description"])
        )
    return "\n".join(lines)


def dispatch(name, arguments):
    handler = _HANDLERS.get(name)
    if handler is None:
        return {"error": "unknown tool {}".format(name)}
    try:
        return handler(**(arguments or {}))
    except TypeError as error:
        return {"error": str(error)}
