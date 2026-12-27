package parcelrates

import "errors"

var (
	// ErrInvalidWeight reports a weight that cannot be shipped.
	ErrInvalidWeight = errors.New("invalid weight")
	// ErrTooHeavy reports a weight above the largest band.
	ErrTooHeavy = errors.New("too heavy")
)

// Quotation is the price offered for one parcel.
type Quotation struct {
	Band       string
	PriceCents int
}

// Quote prices a parcel by its weight.
// A weight of zero grams or less is refused with ErrInvalidWeight.
func Quote(grams int, express bool) (Quotation, error) {
	if grams <= 0 {
		return Quotation{}, ErrInvalidWeight
	}
	band, ok := bandFor(grams)
	if !ok {
		return Quotation{}, ErrTooHeavy
	}
	price := band.PriceCents
	if express {
		price *= 2
	}
	return Quotation{Band: band.Name, PriceCents: price}, nil
}
