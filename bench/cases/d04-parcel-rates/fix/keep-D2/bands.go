package parcelrates

// Band is one weight class of the tariff.
// A parcel weighing exactly LimitGrams belongs to that band, not to the next one.
type Band struct {
	Name       string
	LimitGrams int
	PriceCents int
}

var bands = []Band{
	{Name: "letter", LimitGrams: 500, PriceCents: 300},
	{Name: "parcel", LimitGrams: 2000, PriceCents: 700},
	{Name: "crate", LimitGrams: 10000, PriceCents: 1900},
}

func bandFor(grams int) (Band, bool) {
	for _, band := range bands {
		if grams <= band.LimitGrams {
			return band, true
		}
	}
	return Band{}, false
}
