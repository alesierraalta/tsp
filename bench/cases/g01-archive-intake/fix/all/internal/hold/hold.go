// Package hold keeps the legal holds of the archive: a matter names documents or whole batches, and
// what a hold in force covers is kept until the hold is released or its last day has passed.
package hold

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"example.com/archive/internal/clock"
	"example.com/archive/internal/idgen"
)

// Prefix is the id prefix of a hold.
const Prefix = "hld"

const (
	maxMatter  = 200
	maxTargets = 500
	dateLayout = "2006-01-02"
)

var (
	ErrNotFound = errors.New("hold: no such hold")
	ErrInvalid  = errors.New("hold: invalid hold")
	ErrHeld     = errors.New("hold: under a legal hold")
	ErrReleased = errors.New("hold: already released")
)

// Hold is one legal hold. Until, when present, is the last UTC day the hold is in force.
type Hold struct {
	ID        string   `json:"id"`
	Tenant    string   `json:"tenant"`
	Matter    string   `json:"matter"`
	Documents []string `json:"documents,omitempty"`
	Batches   []string `json:"batches,omitempty"`
	Until     string   `json:"until,omitempty"`
	PlacedBy  string   `json:"placed_by"`
	Placed    string   `json:"placed"`
	Released  string   `json:"released,omitempty"`
}

// DocumentKey is the key a held document is covered under.
func DocumentKey(id string) string { return "doc:" + id }

// BatchKey is the key a held batch is covered under.
func BatchKey(batch string) string { return "batch:" + batch }

// Keys lists what the hold covers.
func (h Hold) Keys() []string {
	keys := make([]string, 0, len(h.Documents)+len(h.Batches))
	for _, id := range h.Documents {
		keys = append(keys, DocumentKey(id))
	}
	for _, batch := range h.Batches {
		keys = append(keys, BatchKey(batch))
	}
	return keys
}

// Active reports whether the hold is in force at an instant.
func (h Hold) Active(now time.Time) bool {
	if h.Released != "" {
		return false
	}
	if h.Until == "" {
		return true
	}
	until, err := time.Parse(dateLayout, h.Until)
	if err != nil {
		return true
	}
	return !clock.Day(now).After(until)
}

// Validate refuses a hold the registry could not apply.
func (h Hold) Validate(now time.Time) error {
	if strings.TrimSpace(h.Matter) == "" {
		return fmt.Errorf("%w: a matter is required", ErrInvalid)
	}
	if len(h.Matter) > maxMatter {
		return fmt.Errorf("%w: the matter is longer than %d bytes", ErrInvalid, maxMatter)
	}
	if h.Tenant == "" {
		return fmt.Errorf("%w: no tenant", ErrInvalid)
	}
	count := len(h.Documents) + len(h.Batches)
	if count == 0 {
		return fmt.Errorf("%w: name at least one document or batch", ErrInvalid)
	}
	if count > maxTargets {
		return fmt.Errorf("%w: more than %d targets", ErrInvalid, maxTargets)
	}
	for _, id := range h.Documents {
		if !idgen.Valid(idgen.Doc, id) {
			return fmt.Errorf("%w: document id %q", ErrInvalid, id)
		}
	}
	for _, batch := range h.Batches {
		if !idgen.Valid(idgen.Batch, batch) {
			return fmt.Errorf("%w: batch id %q", ErrInvalid, batch)
		}
	}
	if h.Until != "" {
		until, err := time.Parse(dateLayout, h.Until)
		if err != nil {
			return fmt.Errorf("%w: until %q is not a YYYY-MM-DD date", ErrInvalid, h.Until)
		}
		if until.Before(clock.Day(now)) {
			return fmt.Errorf("%w: until %s is in the past", ErrInvalid, h.Until)
		}
	}
	return nil
}
