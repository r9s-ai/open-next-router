package dslconfig

import (
	"strings"
)

func NormalizeProviderName(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}


