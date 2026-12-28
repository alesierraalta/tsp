package flags

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Report lists the flags by name.
func Report() string {
	all := Snapshot()
	var report strings.Builder
	for _, name := range slices.Sorted(maps.Keys(all)) {
		state := "off"
		if all[name] {
			state = "on"
		}
		fmt.Fprintf(&report, "%s: %s\n", name, state)
	}
	return report.String()
}
