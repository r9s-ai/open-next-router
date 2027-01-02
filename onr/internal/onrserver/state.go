package onrserver

import (
	"sync"

	"github.com/r9s-ai/open-next-router/onr-core/pkg/keystore"
	"github.com/r9s-ai/open-next-router/onr-core/pkg/models"
	"github.com/r9s-ai/open-next-router/pkg/controlplane"
)

type state struct {
	mu          sync.RWMutex
	keys        *keystore.Store
	modelRouter *models.Router
	redis       *controlplane.Client
	startedAt   int64
}

// Keys returns the current key store and may return nil before one is configured.
// s must not be nil.
func (s *state) Keys() *keystore.Store {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.keys
}

// SetKeys atomically replaces the current key store. keys may be nil.
// s must not be nil.
func (s *state) SetKeys(keys *keystore.Store) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys = keys
}

// ModelRouter returns the current model router and may return nil before one is configured.
// s must not be nil.
func (s *state) ModelRouter() *models.Router {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.modelRouter
}

// SetModelRouter atomically replaces the current model router. r may be nil.
// s must not be nil.
func (s *state) SetModelRouter(r *models.Router) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.modelRouter = r
}

// StartedAtUnix returns the Unix timestamp (seconds) recorded at server start.
// s must not be nil.
func (s *state) StartedAtUnix() int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.startedAt
}

// SetStartedAtUnix records the server start time as a Unix timestamp in seconds.
// s must not be nil.
func (s *state) SetStartedAtUnix(ts int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.startedAt = ts
}
