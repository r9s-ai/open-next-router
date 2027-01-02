package dslconfig

import (
	"strings"
)

// NormalizeProviderName returns s lowercased and TrimSpace'd.
// s may be raw (not pre-trimmed).
func NormalizeProviderName(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}
