package meterry

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// subjectStateStore persists the blocked/unblocked status of subjects and
// the set of processed webhook IDs to avoid duplicate application.
// All methods are safe for concurrent use.
type subjectStateStore struct {
	mu         sync.Mutex
	path       string
	blocked    map[string]bool
	webhookIDs map[string]struct{}
}

type persistedSubjectState struct {
	Blocked    map[string]bool `json:"blocked"`
	WebhookIDs []string        `json:"webhook_ids"`
}

// openSubjectState opens (or creates) the balance-state.json file inside dir,
// loading any previously persisted blocked subjects and webhook IDs.
// dir is TrimSpace'd; returns an error when empty or when the file is unreadable/malformed.
func openSubjectState(dir string) (*subjectStateStore, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("meterry subject state directory is empty")
	}
	s := &subjectStateStore{
		path:       filepath.Join(dir, "balance-state.json"),
		blocked:    map[string]bool{},
		webhookIDs: map[string]struct{}{},
	}
	b, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read meterry balance state: %w", err)
	}
	var p persistedSubjectState
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, fmt.Errorf("decode meterry balance state: %w", err)
	}
	for k, v := range p.Blocked {
		s.blocked[k] = v
	}
	for _, id := range p.WebhookIDs {
		if strings.TrimSpace(id) != "" {
			s.webhookIDs[id] = struct{}{}
		}
	}
	return s, nil
}

// isBlocked reports whether the subject identified by subjectType and subjectID is currently blocked.
// s may be nil (returns false). subjectType and subjectID are used verbatim (not TrimSpace'd here).
// s must not be nil.
func (s *subjectStateStore) isBlocked(subjectType, subjectID string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.blocked[subjectKey(subjectType, subjectID)]
}

// applyWebhook applies a webhook event to the in-memory state and persists it.
// eventID deduplicates repeated deliveries; empty eventIDs are not deduplicated.
// eventType controls the transition: "wallet.insufficient_balance" or "usage_limit.exhausted" blocks;
// "wallet.balance_changed" unblocks. Unknown event types are silently ignored.
// All string parameters are used verbatim. s may be nil (no-op).
// s must not be nil.
func (s *subjectStateStore) applyWebhook(eventID, eventType, subjectType, subjectID string) error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if eventID != "" {
		if _, ok := s.webhookIDs[eventID]; ok {
			return nil
		}
		s.webhookIDs[eventID] = struct{}{}
	}
	key := subjectKey(subjectType, subjectID)
	switch eventType {
	case "wallet.insufficient_balance", "usage_limit.exhausted":
		if key != "" {
			s.blocked[key] = true
		}
	case "wallet.balance_changed":
		if key != "" {
			delete(s.blocked, key)
		}
	}
	return s.persistLocked()
}

// persistLocked writes the current state atomically to the JSON file.
// Must be called with s.mu held.
// s must not be nil.
func (s *subjectStateStore) persistLocked() error {
	ids := make([]string, 0, len(s.webhookIDs))
	for id := range s.webhookIDs {
		ids = append(ids, id)
	}
	b, err := json.Marshal(persistedSubjectState{Blocked: s.blocked, WebhookIDs: ids})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".balance-state-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer func() {
		_ = os.Remove(tmpPath)
	}()
	if _, err := tmp.Write(b); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpPath, s.path)
}

// subjectKey returns a "type/id" composite key used as map key.
// subjectType and subjectID are TrimSpace'd internally; raw values are accepted.
// Returns "" when either component is empty after trimming.
func subjectKey(subjectType, subjectID string) string {
	subjectType = strings.TrimSpace(subjectType)
	subjectID = strings.TrimSpace(subjectID)
	if subjectType == "" || subjectID == "" {
		return ""
	}
	return subjectType + "/" + subjectID
}
