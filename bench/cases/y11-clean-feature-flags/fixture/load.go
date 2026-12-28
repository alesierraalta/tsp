package flags

import (
	"bufio"
	"fmt"
	"io"
	"strings"
)

// Load reads the flags file and applies it as a whole.
func Load(r io.Reader) error {
	changes := map[string]bool{}
	lines := bufio.NewScanner(r)
	number := 0
	for lines.Scan() {
		number++
		line := strings.TrimSpace(lines.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, value, _ := strings.Cut(line, "=")
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		if !valid(name) || (value != "on" && value != "off") {
			return fmt.Errorf("line %d: want name=on or name=off", number)
		}
		changes[name] = value == "on"
	}
	if err := lines.Err(); err != nil {
		return fmt.Errorf("line %d: %w", number+1, err)
	}
	apply(changes)
	return nil
}
