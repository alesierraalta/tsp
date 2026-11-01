package check

import (
	"strings"
	"testing"
)

// The Pi extension (assets/hosts/pi/tsp.ts) tells the debt of a tested change from the debt of an untested one by
// the opening words of the sentence tsp check prints; this pins the Go side of that shared literal.
func TestNoRunDebtOpensWithTheSentenceThePiExtensionMatches(t *testing.T) {
	const prefix = "no TSP run is on record for this branch"
	if !strings.HasPrefix(noRunDebt, prefix) {
		t.Fatalf("noRunDebt = %q: the Pi extension matches %q, change both sides together", noRunDebt, prefix)
	}
	if strings.HasPrefix(noWitnessDebt, prefix) {
		t.Fatalf("noWitnessDebt = %q must not open with the no-run sentence", noWitnessDebt)
	}
}
