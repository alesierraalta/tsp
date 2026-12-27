package printqueue

import (
	"slices"
	"testing"
)

func TestRunPrintsByPriority(t *testing.T) {
	var p Printer
	p.Queue.Push(Job{ID: "low", Priority: 1, Pages: 2})
	p.Queue.Push(Job{ID: "high", Priority: 9, Pages: 3})
	if left := p.Run(10); left != 5 {
		t.Fatalf("left %d", left)
	}
	if !slices.Equal(p.Printed, []string{"high", "low"}) {
		t.Fatalf("printed %v", p.Printed)
	}
}

func TestRunKeepsAJobThatDoesNotFit(t *testing.T) {
	var p Printer
	p.Queue.Push(Job{ID: "big", Priority: 1, Pages: 8})
	if left := p.Run(5); left != 5 || p.Queue.Len() != 1 {
		t.Fatalf("left %d, pending %d", left, p.Queue.Len())
	}
}
