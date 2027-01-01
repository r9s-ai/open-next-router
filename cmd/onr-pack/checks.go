package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/r9s-ai/open-next-router/onr-core/pkg/dslconfig"
	"github.com/r9s-ai/open-next-router/onr-core/pkg/dslmeta"
)

const (
	checkRequiredUsage = "required-usage"
	checkAll           = "all"
)

type checkList []string

// Set implements flag.Value by splitting value on commas, lowercasing and trimming each item,
// and appending the non-empty results to c. c must be non-nil.
func (c *checkList) Set(value string) error {
	for _, item := range strings.Split(value, ",") {
		name := strings.ToLower(strings.TrimSpace(item))
		if name == "" {
			continue
		}
		*c = append(*c, name)
	}
	return nil
}

// String implements flag.Value by returning the comma-joined list of check names.
// c must be non-nil. Flag registration passes the address of opts.checks
// before any flags are parsed, so an empty or nil slice returns "".
func (c *checkList) String() string {
	if len(*c) == 0 {
		return ""
	}
	return strings.Join(*c, ",")
}

// runExtraChecks runs the named extra checks (from checks) against the provider DSL at sourcePath.
// Returns nil immediately when checks is empty after normalization.
// sourcePath must point to a readable file or directory.
func runExtraChecks(sourcePath string, checks checkList) error {
	names, err := normalizeCheckNames(checks)
	if err != nil {
		return err
	}
	if len(names) == 0 {
		return nil
	}
	providers, err := loadProviderFiles(sourcePath)
	if err != nil {
		return err
	}
	var failures []string
	for _, name := range names {
		switch name {
		case checkRequiredUsage:
			failures = append(failures, checkRequiredUsageConfig(providers)...)
		default:
			return fmt.Errorf("unknown check %q", name)
		}
	}
	if len(failures) == 0 {
		return nil
	}
	return fmt.Errorf("%s", formatCheckFailures(failures))
}

// normalizeCheckNames deduplicates and expands the check names in checks:
// "all" expands to all known individual checks; unknown names return an error.
// Returns nil, nil when checks is empty.
func normalizeCheckNames(checks checkList) ([]string, error) {
	seen := map[string]struct{}{}
	var out []string
	for _, name := range checks {
		switch name {
		case checkAll:
			if _, ok := seen[checkRequiredUsage]; !ok {
				seen[checkRequiredUsage] = struct{}{}
				out = append(out, checkRequiredUsage)
			}
		case checkRequiredUsage:
			if _, ok := seen[name]; !ok {
				seen[name] = struct{}{}
				out = append(out, name)
			}
		default:
			return nil, fmt.Errorf("unknown check %q (known: %s, %s)", name, checkRequiredUsage, checkAll)
		}
	}
	return out, nil
}

// loadProviderFiles loads all provider files from sourcePath (a file or directory)
// and returns them in registry list order. sourcePath must exist and be readable.
func loadProviderFiles(sourcePath string) ([]dslconfig.ProviderFile, error) {
	info, err := os.Stat(sourcePath)
	if err != nil {
		return nil, err
	}
	reg := dslconfig.NewRegistry()
	if info.IsDir() {
		if _, err := reg.ReloadFromDir(sourcePath); err != nil {
			return nil, err
		}
	} else {
		if _, err := reg.ReloadFromFile(sourcePath); err != nil {
			return nil, err
		}
	}
	names := reg.ListProviderNames()
	providers := make([]dslconfig.ProviderFile, 0, len(names))
	for _, name := range names {
		p, ok := reg.GetProvider(name)
		if !ok {
			continue
		}
		providers = append(providers, p)
	}
	return providers, nil
}

// checkRequiredUsageConfig returns a list of human-readable failure messages for every
// chat.completions routing match that lacks a corresponding usage_extract configuration.
// providers may be nil or empty (returns nil).
func checkRequiredUsageConfig(providers []dslconfig.ProviderFile) []string {
	var failures []string
	for _, provider := range providers {
		for _, match := range provider.Routing.Matches {
			if strings.TrimSpace(match.API) != "chat.completions" {
				continue
			}
			if !looksLikeChatCompletionsPath(match.SetPath) {
				continue
			}
			if match.Stream == nil {
				missingNonStream := !hasUsageExtractFor(provider, false)
				missingStream := !hasUsageExtractFor(provider, true)
				switch {
				case missingNonStream && missingStream:
					failures = append(failures, requiredUsageFailure(provider, match, "any"))
				case missingNonStream:
					failures = append(failures, requiredUsageFailure(provider, match, "false"))
				case missingStream:
					failures = append(failures, requiredUsageFailure(provider, match, "true"))
				}
				continue
			}
			if !hasUsageExtractFor(provider, *match.Stream) {
				failures = append(failures, requiredUsageFailure(provider, match, fmt.Sprintf("%v", *match.Stream)))
			}
		}
	}
	sort.Strings(failures)
	return failures
}

// looksLikeChatCompletionsPath reports whether expr (a DSL set_path expression)
// looks like a chat/completions upstream path. expr is lowercased and TrimSpace'd internally.
func looksLikeChatCompletionsPath(expr string) bool {
	v := strings.ToLower(strings.TrimSpace(expr))
	return strings.Contains(v, "chat/completions")
}

// hasUsageExtractFor reports whether provider has a usage_extract configuration
// for the chat.completions API with the given stream flag.
func hasUsageExtractFor(provider dslconfig.ProviderFile, stream bool) bool {
	_, ok := provider.Usage.Select(&dslmeta.Meta{API: "chat.completions", IsStream: stream})
	return ok
}

// requiredUsageFailure returns a human-readable failure message for a provider routing match
// that is missing a usage_extract configuration. stream is the string representation of the
// stream flag value ("true", "false", or "any") that is missing the configuration.
func requiredUsageFailure(provider dslconfig.ProviderFile, match dslconfig.RoutingMatch, stream string) string {
	return fmt.Sprintf(
		"required-usage\nprovider: %s\nfile: %s\nmatch: api=%q stream=%v\nupstream: %s\nfix: add metrics { usage_extract ... } for this match",
		provider.Name,
		displayProviderPath(provider.Path),
		match.API,
		stream,
		displayStringExpr(match.SetPath),
	)
}

// displayProviderPath returns a relative path for display when path is under the working
// directory; otherwise returns the original path unchanged.
func displayProviderPath(path string) string {
	if rel, err := filepath.Rel(".", path); err == nil && !strings.HasPrefix(rel, "..") {
		return rel
	}
	return path
}

// displayStringExpr strips surrounding quotes from a DSL string expression for display.
// If expr is a valid Go-quoted string, it is unquoted; otherwise the trimmed raw value is returned.
func displayStringExpr(expr string) string {
	raw := strings.TrimSpace(expr)
	if v, err := strconv.Unquote(raw); err == nil {
		return v
	}
	return raw
}

// formatCheckFailures formats failures as a bulleted list with proper indentation.
// Each failure string may contain embedded newlines; they are indented under their bullet.
// failures must be non-nil and non-empty.
func formatCheckFailures(failures []string) string {
	lines := make([]string, 0, len(failures))
	for _, failure := range failures {
		lines = append(lines, "  - "+strings.ReplaceAll(failure, "\n", "\n    "))
	}
	return strings.Join(lines, "\n")
}
