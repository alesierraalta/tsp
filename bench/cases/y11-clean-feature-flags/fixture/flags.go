// Package flags holds the switches of a running server.
package flags

import (
	"errors"
	"maps"
	"strings"
	"sync"
)

// ErrName reports a name no flag can have.
var ErrName = errors.New("a flag name is one non-empty line")

var (
	lock    sync.RWMutex
	current = map[string]bool{}
)

// Set turns a flag on or off for the whole process.
func Set(name string, on bool) error {
	name = strings.TrimSpace(name)
	if !valid(name) {
		return ErrName
	}
	lock.Lock()
	defer lock.Unlock()
	current[name] = on
	return nil
}

func valid(name string) bool {
	return name != "" && !strings.ContainsAny(name, "\r\n")
}

// Enabled says whether a flag is on.
func Enabled(name string) bool {
	lock.RLock()
	defer lock.RUnlock()
	return current[strings.TrimSpace(name)]
}

// Snapshot returns a copy of all flags.
func Snapshot() map[string]bool {
	lock.RLock()
	defer lock.RUnlock()
	return maps.Clone(current)
}

func apply(changes map[string]bool) {
	lock.Lock()
	defer lock.Unlock()
	maps.Copy(current, changes)
}
