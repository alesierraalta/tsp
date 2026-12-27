package tipsplit

import "errors"

// ErrInvalidSplit reports a negative amount or a group with nobody in it.
var ErrInvalidSplit = errors.New("invalid split")

// Split divides cents among people.
// The shares add up to exactly cents and differ by at most one cent, with the larger shares first.
// A negative amount or fewer than one person is refused with ErrInvalidSplit.
func Split(cents, people int) ([]int, error) {
	if cents < 0 || people < 1 {
		return nil, ErrInvalidSplit
	}
	shares := make([]int, people)
	base, extra := cents/people, cents%people
	for i := range shares {
		shares[i] = base
		if i < extra {
			shares[i]++
		}
	}
	return shares, nil
}
