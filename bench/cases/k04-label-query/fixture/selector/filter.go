// Package selector builds label selectors.
package selector

import (
	"errors"
	"fmt"
	"regexp"
)

// Op is the comparison a filter applies.
type Op int

// The supported comparisons.
const (
	Eq Op = iota
	NotEq
	In
)

// Filter is one condition picked by the user.
type Filter struct {
	Label  string
	Op     Op
	Values []string
}

var labelName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (f Filter) validate() error {
	if !labelName.MatchString(f.Label) {
		return fmt.Errorf("invalid label name %q", f.Label)
	}
	switch f.Op {
	case Eq, NotEq:
		if len(f.Values) != 1 {
			return fmt.Errorf("label %s: exactly one value is required", f.Label)
		}
	case In:
		if len(f.Values) == 0 {
			return fmt.Errorf("label %s: at least one value is required", f.Label)
		}
	default:
		return errors.New("unknown operator")
	}
	return nil
}
