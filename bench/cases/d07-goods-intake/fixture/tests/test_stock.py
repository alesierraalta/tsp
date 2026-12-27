import pytest

from intake.stock import Stock


def test_books_a_delivery():
    stock = Stock()
    assert stock.receive([{"sku": "bolt", "quantity": 4}, {"sku": " bolt ", "quantity": 1}]) == 2
    assert stock.units("bolt") == 5


def test_refuses_a_negative_quantity():
    with pytest.raises(ValueError):
        Stock().receive([{"sku": "nut", "quantity": -2}])
