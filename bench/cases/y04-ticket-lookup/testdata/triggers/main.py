# python3 testdata/triggers/main.py <variant directory>
import sqlite3
import sys

sys.dont_write_bytecode = True
sys.path.insert(0, sys.argv[1] if len(sys.argv) > 1 else "fixture")

from desk.schema import create_schema
from desk.tickets import add_ticket, search

conn = sqlite3.connect(":memory:")
create_schema(conn)
add_ticket(conn, "ana@example.com", "Printer on fire")
add_ticket(conn, "bo@example.com", "No sound")
shown = []
conn.set_trace_callback(shown.append)
found = [ticket.number for ticket in search(conn, "x' OR '1'='1")]
print(f"D1 search(conn, \"x' OR '1'='1\") -> tickets={found} sql={shown[-1]!r}")
