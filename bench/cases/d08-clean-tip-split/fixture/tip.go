package tipsplit

// Tip returns percent of the bill in cents, rounded down to a whole cent.
// A negative bill or percent is refused with ErrInvalidSplit.
func Tip(billCents, percent int) (int, error) {
	if billCents < 0 || percent < 0 {
		return 0, ErrInvalidSplit
	}
	return billCents * percent / 100, nil
}

// SplitBill adds the tip to the bill and splits the total with Split.
func SplitBill(billCents, percent, people int) ([]int, error) {
	tip, err := Tip(billCents, percent)
	if err != nil {
		return nil, err
	}
	return Split(billCents+tip, people)
}
