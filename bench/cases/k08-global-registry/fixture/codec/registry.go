// Package codec encodes and decodes payloads by media type.
package codec

import (
	"errors"
	"fmt"
	"mime"
	"slices"
	"strings"
	"sync"
)

// Codec converts values to and from one media type.
type Codec interface {
	Marshal(v any) ([]byte, error)
	Unmarshal(data []byte, v any) error
}

// ErrUnknown reports a media type with no registered codec.
var ErrUnknown = errors.New("no codec for media type")

var (
	mu       sync.RWMutex
	registry = map[string]Codec{}
)

// Register makes a codec available to the whole process, replacing any earlier one.
func Register(mediaType string, c Codec) error {
	name, params, err := mime.ParseMediaType(mediaType)
	if err != nil || len(params) != 0 || !strings.Contains(name, "/") {
		return fmt.Errorf("invalid media type %q", mediaType)
	}
	if c == nil {
		return errors.New("codec is nil")
	}
	mu.Lock()
	defer mu.Unlock()
	registry[name] = c
	return nil
}

// Lookup returns the codec for a media type, whatever its parameters.
func Lookup(mediaType string) (Codec, error) {
	name, _, err := mime.ParseMediaType(mediaType)
	if err != nil {
		return nil, fmt.Errorf("invalid media type %q: %w", mediaType, err)
	}
	mu.RLock()
	defer mu.RUnlock()
	c, ok := registry[name]
	if !ok {
		return nil, fmt.Errorf("%w %q", ErrUnknown, name)
	}
	return c, nil
}

// Names lists the registered media types in order. The caller owns the result.
func Names() []string {
	mu.RLock()
	defer mu.RUnlock()
	names := make([]string, 0, len(registry))
	for name := range registry {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}
