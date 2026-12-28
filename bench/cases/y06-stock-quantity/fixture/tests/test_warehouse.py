import pytest

from warehouse.quantity import QuantityError, parse_quantity
from warehouse.receipt import receipt_line
from warehouse.stock import Stock


def test_parse_quantity_works_out_a_sum():
    assert parse_quantity(" 12*4 + 3 ") == 51
    assert parse_quantity("(10+2)/4") == 3


@pytest.mark.parametrize("text", ["", "five", "3-4", "7/2", "1/0"])
def test_parse_quantity_rejects(text):
    with pytest.raises(QuantityError):
        parse_quantity(text)


def test_stock_adds_up_and_keeps_its_total_on_error():
    stock = Stock()
    stock.receive("A-1", "9")
    assert stock.receive("A-1", "51") == 60
    with pytest.raises(QuantityError):
        stock.receive("A-1", "x")
    assert stock.on_hand("A-1") == 60


def test_receipt_line():
    assert receipt_line("A-1", 51, 60) == "A-1: +51 (now 60)"
