package statement_test

import (
	"testing"
	"time"

	"example.com/shiptrack/internal/clock"
	"example.com/shiptrack/internal/identity"
	"example.com/shiptrack/internal/money"
	"example.com/shiptrack/internal/statement"
)

func TestTaxCeilingIsBaseNotBasePlusFuel(t *testing.T) {
	partner := identity.Partner{ID: "shop", Tenant: "acme", Name: "Shop"}
	items := []statement.Item{{
		Shipment: "shp_1",
		Carrier:  "fast",
		Service:  "ground",
		Lane:     "us-east",
		Grams:    1000,
		Base:     money.Amount(100),
		Fuel:     money.Amount(100),
		At:       time.Date(2024, 5, 10, 12, 0, 0, 0, time.UTC),
	}}
	// 60% of (100+100) = 120 > Base (100), so ceiling Base must refuse it.
	if _, err := statement.Build(partner, clock.Period{Year: 2024, Month: 5}, items, 6000, 10, time.Date(2024, 6, 15, 12, 0, 0, 0, time.UTC)); err == nil {
		t.Fatal("expected statement.Build to refuse tax (120) exceeding line Base freight (100)")
	}
}

func TestBuildRespectsMaxLines(t *testing.T) {
	partner := identity.Partner{ID: "shop", Tenant: "acme", Name: "Shop"}
	item := statement.Item{
		Shipment: "shp_1",
		Carrier:  "fast",
		Service:  "ground",
		Lane:     "us-east",
		Grams:    1000,
		Base:     money.Amount(100),
		Fuel:     money.Amount(10),
		At:       time.Date(2024, 5, 10, 12, 0, 0, 0, time.UTC),
	}
	items := []statement.Item{item, item, item}
	if _, err := statement.Build(partner, clock.Period{Year: 2024, Month: 5}, items, 1900, 2, time.Date(2024, 6, 15, 12, 0, 0, 0, time.UTC)); err == nil {
		t.Fatal("expected statement.Build to refuse 3 items when maxLines=2")
	}
}
