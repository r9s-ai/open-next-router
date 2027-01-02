package models

import (
	"errors"
	"os"
	"sort"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

type Strategy string

const (
	StrategyRoundRobin Strategy = "round_robin"
)

type Route struct {
	Providers []string `yaml:"providers"`
	Strategy  Strategy `yaml:"strategy"`
	OwnedBy   string   `yaml:"owned_by"`
}

type File struct {
	Models map[string]Route `yaml:"models"`
}

// Router holds model -> providers routing and per-model round-robin state.
type Router struct {
	mu      sync.Mutex
	routes  map[string]Route
	nextIdx map[string]int
}

// NewRouter returns a non-nil router seeded with the given model→route mapping.
// routes may be nil or empty (produces an empty router). Map keys are normalized
// (trimmed); empty keys and routes with no providers are silently dropped.
func NewRouter(routes map[string]Route) *Router {
	out := &Router{
		routes:  map[string]Route{},
		nextIdx: map[string]int{},
	}
	for id, r := range routes {
		mid := normalizeModelID(id)
		if mid == "" {
			continue
		}
		out.routes[mid] = normalizeRoute(r)
	}
	return out
}

// Models requires a non-nil Router receiver.
// It returns a sorted slice of all configured model IDs (already normalized/trimmed).
func (r *Router) Models() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, 0, len(r.routes))
	for id := range r.routes {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// NextProvider requires a non-nil Router receiver.
// modelID is normalized (trimmed) before lookup; raw (untrimmed) value is accepted.
// Returns the next provider name in round-robin order, or "", false when the model
// is unknown or has no configured providers.
func (r *Router) NextProvider(modelID string) (string, bool) {
	id := normalizeModelID(modelID)
	if id == "" {
		return "", false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	rt, ok := r.routes[id]
	if !ok || len(rt.Providers) == 0 {
		return "", false
	}
	strategy := rt.Strategy
	if strategy == "" {
		strategy = StrategyRoundRobin
	}
	switch strategy {
	case StrategyRoundRobin:
		i := r.nextIdx[id] % len(rt.Providers)
		r.nextIdx[id] = (i + 1) % len(rt.Providers)
		return rt.Providers[i], true
	default:
		// Unknown strategy: fall back to round-robin for forward compatibility.
		i := r.nextIdx[id] % len(rt.Providers)
		r.nextIdx[id] = (i + 1) % len(rt.Providers)
		return rt.Providers[i], true
	}
}

// ToOpenAIList returns an OpenAI-compatible model list object with created=0.
// Requires a non-nil Router receiver.
func (r *Router) ToOpenAIList() map[string]any {
	return r.ToOpenAIListAt(0)
}

// ToOpenAIListAt returns an OpenAI-compatible model list object using createdAtUnix as the
// "created" timestamp for each model entry. createdAtUnix <= 0 is clamped to 0.
// Requires a non-nil Router receiver.
func (r *Router) ToOpenAIListAt(createdAtUnix int64) map[string]any {
	created := createdAtUnix
	if created <= 0 {
		created = 0
	}
	data := make([]any, 0)
	for _, id := range r.Models() {
		data = append(data, map[string]any{
			"id":       id,
			"created":  created,
			"owned_by": "custom",
		})
	}
	return map[string]any{
		"object": "list",
		"data":   data,
	}
}

// Load reads a model routing file from path and returns a Router.
// path is trimmed internally; an empty path returns an empty router without error.
// If the file does not exist, returns an empty router and nil error.
func Load(path string) (*Router, error) {
	p := strings.TrimSpace(path)
	if p == "" {
		return NewRouter(nil), nil
	}
	// #nosec G304 -- path is provided by trusted config.
	b, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return NewRouter(nil), nil
		}
		return nil, err
	}
	var f File
	if err := yaml.Unmarshal(b, &f); err != nil {
		return nil, err
	}
	return NewRouter(f.Models), nil
}

func normalizeModelID(s string) string {
	return strings.TrimSpace(s)
}

func normalizeRoute(r Route) Route {
	out := r
	out.OwnedBy = strings.TrimSpace(out.OwnedBy)
	if out.Strategy == "" {
		out.Strategy = StrategyRoundRobin
	}
	provs := make([]string, 0, len(out.Providers))
	for _, p := range out.Providers {
		p = strings.ToLower(strings.TrimSpace(p))
		if p == "" {
			continue
		}
		provs = append(provs, p)
	}
	out.Providers = provs
	return out
}
