import sqlite3

import pytest

from desk.page import render_line
from desk.schema import create_schema
from desk.tickets import add_ticket, close_ticket, search


@pytest.fixture
def conn():
    conn = sqlite3.connect(":memory:")
    create_schema(conn)
    add_ticket(conn, "Ana@example.com", "Printer on fire")
    add_ticket(conn, "bo@example.com", "No sound")
    yield conn
    conn.close()


def test_search_ignores_case_and_spaces(conn):
    assert [t.subject for t in search(conn, "  ANA@example.com ")] == ["Printer on fire"]


def test_search_with_nothing_typed(conn):
    assert search(conn, "   ") == []


def test_close_ticket_once(conn):
    assert close_ticket(conn, 1) is True
    assert close_ticket(conn, 1) is False


def test_render_line(conn):
    assert render_line(search(conn, "bo@example.com")[0]) == "#2 [open] No sound"
