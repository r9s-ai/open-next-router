package service

import (
	"os"
	"path/filepath"
	"testing"
)

// TestNewServiceRedisDisabledIsNonNil verifies that New returns a non-nil *Service
// when Redis is disabled in the config. This documents that Config() and Client()
// always have a valid non-nil receiver — their removed "if s == nil" guards were dead
// because New returns a non-nil *Service on success or an error, never (nil, nil).
func TestNewServiceRedisDisabledIsNonNil(t *testing.T) {
	p := filepath.Join(t.TempDir(), "onr.yaml")
	if err := os.WriteFile(p, []byte("auth:\n  api_key: \"k\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := New(p)
	if err != nil {
		t.Fatalf("New: err=%v", err)
	}
	if s == nil {
		t.Fatal("New: returned nil Service")
	}
	if s.Config() == nil {
		t.Fatal("Config() returned nil on a valid Service")
	}
	// Redis is disabled in the minimal config — Client() must return nil.
	if s.Client() != nil {
		t.Fatal("Client() should be nil when Redis is disabled")
	}
	// Close must be a no-op when Redis is disabled.
	if err := s.Close(); err != nil {
		t.Fatalf("Close: err=%v", err)
	}
}
