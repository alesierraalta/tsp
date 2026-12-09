package config

import (
	"testing"
	"time"

	"example.com/ledgerclose/internal/calendar"
)

func TestWindowAllowsPreviousMonthWithWindowOne(t *testing.T) {
	cfg := Config{CloseWindow: 1}
	now := time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC)
	prev := calendar.Period("2026-03")

	if err := cfg.WindowAllows(prev, now); err != nil {
		t.Fatalf("expected previous finished month %s to be allowed with CloseWindow=1, got %v", prev, err)
	}
}
