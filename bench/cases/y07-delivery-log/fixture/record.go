package deliverylog

import (
	"fmt"
	"io"
	"time"
)

// Record adds a delivery to the log.
func Record(w io.Writer, at time.Time, delivery Delivery) error {
	stamp := at.UTC().Format(time.RFC3339)
	_, err := fmt.Fprintf(w, "%s\t%s\t%s\n", stamp, delivery.Event, delivery.Sender)
	return err
}
