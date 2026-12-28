package deliverylog

import (
	"fmt"
	"io"
	"strings"
	"time"
	"unicode"
)

// Record adds a delivery to the log.
func Record(w io.Writer, at time.Time, delivery Delivery) error {
	stamp := at.UTC().Format(time.RFC3339)
	_, err := fmt.Fprintf(w, "%s\t%s\t%s\n", stamp, field(delivery.Event), field(delivery.Sender))
	return err
}

func field(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, value)
}
