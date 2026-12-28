def create_schema(conn):
    conn.execute(
        "CREATE TABLE tickets (number INTEGER PRIMARY KEY, email TEXT NOT NULL,"
        " subject TEXT NOT NULL, status TEXT NOT NULL DEFAULT 'open')"
    )
