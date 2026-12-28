from dataclasses import dataclass


@dataclass(frozen=True)
class Ticket:
    number: int
    subject: str
    status: str


def add_ticket(conn, email, subject):
    email, subject = email.strip().lower(), subject.strip()
    if not email or not subject:
        raise ValueError("an address and a subject are required")
    with conn:
        cursor = conn.execute("INSERT INTO tickets (email, subject) VALUES (?, ?)", (email, subject))
    return cursor.lastrowid


def search(conn, email):
    email = email.strip().lower()
    if not email:
        return []
    query = "SELECT number, subject, status FROM tickets WHERE email = ? ORDER BY number"
    return [Ticket(*row) for row in conn.execute(query, (email,))]


def close_ticket(conn, number):
    with conn:
        cursor = conn.execute(
            "UPDATE tickets SET status = 'closed' WHERE number = ? AND status = 'open'", (number,)
        )
    return cursor.rowcount == 1
