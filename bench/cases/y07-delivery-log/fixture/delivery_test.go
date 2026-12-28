package deliverylog

import (
	"bytes"
	"errors"
	"testing"
	"time"
)

var noon = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

func TestParse(t *testing.T) {
	got, err := Parse([]byte(`{"event":"paid","sender":"Acme Ltd"}`))
	if err != nil || got != (Delivery{"paid", "Acme Ltd"}) {
		t.Fatal(got, err)
	}
}

func TestParseRefusesAMissingSender(t *testing.T) {
	if _, err := Parse([]byte(`{"event":"paid"}`)); !errors.Is(err, ErrBody) {
		t.Fatal(err)
	}
}

func TestRecord(t *testing.T) {
	var log bytes.Buffer
	if err := Record(&log, noon, Delivery{"paid", "Acme Ltd"}); err != nil {
		t.Fatal(err)
	}
	if log.String() != "2026-03-01T12:00:00Z\tpaid\tAcme Ltd\n" {
		t.Fatalf("%q", log.String())
	}
}

func TestEntriesAndCount(t *testing.T) {
	var log bytes.Buffer
	Record(&log, noon, Delivery{"paid", "a"})
	Record(&log, noon, Delivery{"refund", "b"})
	entries, err := Entries(&log)
	if err != nil || len(entries) != 2 || CountByEvent(entries)["paid"] != 1 {
		t.Fatal(entries, err)
	}
}
