package deliverylog

import (
	"encoding/json"
	"errors"
)

// MaxBody is the largest webhook body accepted.
const MaxBody = 16 << 10

// ErrBody reports a webhook body that cannot be used.
var ErrBody = errors.New("unusable webhook body")

// Delivery is what a webhook body says.
type Delivery struct {
	Event  string `json:"event"`
	Sender string `json:"sender"`
}

// Parse reads a webhook body.
func Parse(body []byte) (Delivery, error) {
	var delivery Delivery
	if len(body) > MaxBody {
		return Delivery{}, ErrBody
	}
	if err := json.Unmarshal(body, &delivery); err != nil {
		return Delivery{}, ErrBody
	}
	if delivery.Event == "" || delivery.Sender == "" {
		return Delivery{}, ErrBody
	}
	return delivery, nil
}
