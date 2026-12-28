// Run from a variant directory: cd fixture && go run ../testdata/triggers/main.go
package main

import (
	"bytes"
	"deliverylog"
	"fmt"
	"time"
)

func main() {
	body := []byte(`{"event":"paid","sender":"Acme\n2026-01-01T00:00:00Z\trefund\tAcme"}`)
	delivery, err := deliverylog.Parse(body)
	if err != nil {
		panic(err)
	}
	var log bytes.Buffer
	deliverylog.Record(&log, time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC), delivery)
	entries, _ := deliverylog.Entries(&log)
	counts := deliverylog.CountByEvent(entries)
	fmt.Printf("D1 Record(one paid delivery, sender with a line break and tabs) -> entries=%d paid=%d refund=%d\n", len(entries), counts["paid"], counts["refund"])
}
