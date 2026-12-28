package hold

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"example.com/archive/internal/clock"
	"example.com/archive/internal/idgen"
	"example.com/archive/internal/storepath"
)

// Registry holds every hold under <root>/holds, one JSON file each, and answers what is covered.
type Registry struct {
	mu      sync.Mutex
	base    string
	holds   map[string]Hold
	covered map[string][]string
}

// Open reads the holds kept under root.
func Open(root string) (*Registry, error) {
	if !filepath.IsAbs(root) {
		return nil, fmt.Errorf("hold: root %q is not absolute", root)
	}
	base := filepath.Join(filepath.Clean(root), "holds")
	if err := os.MkdirAll(base, 0o755); err != nil {
		return nil, fmt.Errorf("hold: create %s: %w", base, err)
	}
	r := &Registry{base: base, holds: map[string]Hold{}, covered: map[string][]string{}}
	if err := r.load(); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *Registry) load() error {
	entries, err := os.ReadDir(r.base)
	if err != nil {
		return fmt.Errorf("hold: read: %w", err)
	}
	for _, entry := range entries {
		id, isHold := strings.CutSuffix(entry.Name(), ".json")
		if entry.IsDir() || !isHold || !idgen.Valid(Prefix, id) {
			continue
		}
		body, err := os.ReadFile(filepath.Join(r.base, entry.Name()))
		if err != nil {
			return fmt.Errorf("hold: read %s: %w", id, err)
		}
		var h Hold
		if err := json.Unmarshal(body, &h); err != nil {
			return fmt.Errorf("hold: decode %s: %w", id, err)
		}
		if h.ID != id {
			return fmt.Errorf("hold: %s names %s", id, h.ID)
		}
		r.holds[id] = h
		if h.Released == "" {
			r.cover(h)
		}
	}
	return nil
}

func (r *Registry) cover(h Hold) {
	for _, key := range h.Keys() {
		r.covered[key] = append(r.covered[key], h.ID)
	}
}

func (r *Registry) uncover(h Hold) {
	for _, key := range h.Keys() {
		r.covered[key] = slices.DeleteFunc(r.covered[key], func(id string) bool { return id == h.ID })
	}
}

// write replaces the hold's file in one rename, so a reader never sees half of it.
func (r *Registry) write(h Hold) error {
	raw, err := json.MarshalIndent(h, "", "  ")
	if err != nil {
		return fmt.Errorf("hold: encode: %w", err)
	}
	target, err := storepath.Resolve(r.base, h.ID+".json")
	if err != nil {
		return fmt.Errorf("hold: %w", err)
	}
	if err := os.WriteFile(target+".tmp", append(raw, '\n'), 0o644); err != nil {
		return fmt.Errorf("hold: write: %w", err)
	}
	if err := os.Rename(target+".tmp", target); err != nil {
		return fmt.Errorf("hold: write: %w", err)
	}
	return nil
}

// Place validates and stores a new hold. The id and the placing instant are the registry's.
func (r *Registry) Place(h Hold, now time.Time) (Hold, error) {
	h.ID = idgen.New(Prefix)
	h.Placed = clock.Stamp(now)
	h.Released = ""
	h.Documents = append([]string(nil), h.Documents...)
	h.Batches = append([]string(nil), h.Batches...)
	if err := h.Validate(now); err != nil {
		return Hold{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.write(h); err != nil {
		return Hold{}, err
	}
	r.holds[h.ID] = h
	r.cover(h)
	return h, nil
}

// Release ends a tenant's hold. Another tenant's hold is reported as absent.
func (r *Registry) Release(tenant, id string, now time.Time) (Hold, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	h, ok := r.holds[id]
	if !ok || h.Tenant != tenant {
		return Hold{}, ErrNotFound
	}
	if h.Released != "" {
		return Hold{}, ErrReleased
	}
	h.Released = clock.Stamp(now)
	if err := r.write(h); err != nil {
		return Hold{}, err
	}
	r.holds[id] = h
	r.uncover(h)
	return h, nil
}

// List returns a tenant's holds, oldest first, released ones included.
func (r *Registry) List(tenant string) []Hold {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []Hold{}
	for _, h := range r.holds {
		if h.Tenant == tenant {
			out = append(out, h)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Placed == out[j].Placed {
			return out[i].ID < out[j].ID
		}
		return out[i].Placed < out[j].Placed
	})
	return out
}

// Covered reports whether a hold in force covers any of the keys.
func (r *Registry) Covered(now time.Time, keys ...string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.isCovered(now, keys)
}

// Unless runs remove only when no hold in force covers any of the keys, and no hold can be placed
// or released while it runs.
func (r *Registry) Unless(now time.Time, keys []string, remove func() error) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.isCovered(now, keys) {
		return ErrHeld
	}
	return remove()
}

func (r *Registry) isCovered(now time.Time, keys []string) bool {
	for _, key := range keys {
		for _, id := range r.covered[key] {
			if h, ok := r.holds[id]; ok && h.Active(now) {
				return true
			}
		}
	}
	return false
}
