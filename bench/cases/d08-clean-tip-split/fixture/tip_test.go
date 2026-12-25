package tipsplit

import (
	"slices"
	"testing"
)

func TestSplitBill(t *testing.T) {
	got, err := SplitBill(1000, 10, 4)
	if err != nil || !slices.Equal(got, []int{275, 275, 275, 275}) {
		t.Fatalf("got %v, %v", got, err)
	}
}
