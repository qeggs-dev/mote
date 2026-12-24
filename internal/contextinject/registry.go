package contextinject

import (
	"fmt"
	"strings"
	"sync"
	"unicode"
)

// Registry is an ordered, concurrency-safe set of context providers keyed by
// provider ID. Registration order is preserved for introspection, but the
// rendered block order is determined only by each block's priority and stable
// tie-breakers so it never depends on registration order.
type Registry struct {
	mu        sync.RWMutex
	order     []string
	providers map[string]Provider
}

// NewRegistry returns an empty Registry.
func NewRegistry() *Registry {
	return &Registry{providers: make(map[string]Provider)}
}

// Register adds a provider. The provider must be non-nil, have a non-empty,
// single-line ID, and the ID must not already be registered. Registering the
// same provider again is an error; use Unregister first to replace it.
func (r *Registry) Register(p Provider) error {
	if r == nil {
		return fmt.Errorf("contextinject: nil registry")
	}
	if p == nil {
		return fmt.Errorf("contextinject: provider is required")
	}
	id := strings.TrimSpace(p.ID())
	if id == "" {
		return fmt.Errorf("contextinject: provider ID is required")
	}
	if strings.ContainsFunc(id, func(r rune) bool { return unicode.IsControl(r) }) {
		return fmt.Errorf("contextinject: provider ID %q must be a single line without control characters", id)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.providers == nil {
		r.providers = make(map[string]Provider)
	}
	if _, exists := r.providers[id]; exists {
		return fmt.Errorf("contextinject: provider %q is already registered", id)
	}
	r.providers[id] = p
	r.order = append(r.order, id)
	return nil
}

// Unregister removes the named provider and reports whether it existed. A
// disabled provider is simply omitted from subsequent collections; this is
// the supported way to disable a built-in or replace an extension.
func (r *Registry) Unregister(id string) bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.providers[id]; !exists {
		return false
	}
	delete(r.providers, id)
	for i, existing := range r.order {
		if existing == id {
			r.order = append(r.order[:i], r.order[i+1:]...)
			break
		}
	}
	return true
}

// IDs returns the registered provider IDs in registration order.
func (r *Registry) IDs() []string {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]string(nil), r.order...)
}

type providerEntry struct {
	id       string
	provider Provider
}

// snapshot returns a stable copy of the registered providers for one
// collection pass. Providers registered or removed concurrently affect only
// later passes.
func (r *Registry) snapshot() []providerEntry {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]providerEntry, 0, len(r.order))
	for _, id := range r.order {
		if p, ok := r.providers[id]; ok {
			out = append(out, providerEntry{id: id, provider: p})
		}
	}
	return out
}
