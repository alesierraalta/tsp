package parcelrates

import (
	"errors"
	"testing"
)

func TestQuotePricesByBand(t *testing.T) {
	got, err := Quote(1200, false)
	if err != nil || got.Band != "parcel" || got.PriceCents != 700 {
		t.Fatalf("got %+v, %v", got, err)
	}
	got, err = Quote(100, true)
	if err != nil || got.PriceCents != 600 {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestQuoteRefusesImpossibleWeights(t *testing.T) {
	if _, err := Quote(-1, false); !errors.Is(err, ErrInvalidWeight) {
		t.Fatalf("got %v", err)
	}
	if _, err := Quote(20000, false); !errors.Is(err, ErrTooHeavy) {
		t.Fatalf("got %v", err)
	}
}
