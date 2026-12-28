package selector

import (
	"fmt"
	"strings"
	"sync"
)

// Builder turns filters into selectors. It is safe for concurrent use.
type Builder struct {
	mu    sync.Mutex
	cache map[string]string
	limit int
}

// NewBuilder returns a builder with an empty cache.
func NewBuilder() *Builder {
	return &Builder{cache: map[string]string{}, limit: 256}
}

// Build returns the selector for the filters.
func (b *Builder) Build(filters []Filter) (string, error) {
	for _, f := range filters {
		if err := f.validate(); err != nil {
			return "", err
		}
	}
	key := cacheKey(filters)

	b.mu.Lock()
	defer b.mu.Unlock()
	if found, ok := b.cache[key]; ok {
		return found, nil
	}
	matchers := make([]string, len(filters))
	for i, f := range filters {
		matchers[i] = render(f)
	}
	out := "{" + strings.Join(matchers, ",") + "}"
	if len(b.cache) >= b.limit {
		clear(b.cache)
	}
	b.cache[key] = out
	return out, nil
}

func cacheKey(filters []Filter) string {
	parts := make([]string, len(filters))
	for i, f := range filters {
		parts[i] = fmt.Sprintf("%s %d %s", f.Label, f.Op, strings.Join(f.Values, ","))
	}
	return strings.Join(parts, ";")
}
