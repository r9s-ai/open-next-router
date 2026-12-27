package dslconfig

import (
	"strings"

	"github.com/r9s-ai/open-next-router/onr-core/pkg/jsonutil"
)

type usageRootConfig struct {
	Path string
	// Key, when non-empty, stores the extracted value under this key in the
	// merged usage dict instead of flattening its fields. Use this to preserve
	// the sub-object's identity (e.g. key="tool_usage" keeps
	// merged["tool_usage"] = {…} rather than merging its fields into the root).
	Key           string
	Event         string
	EventOptional bool
	// ExcludeFields lists top-level key names to drop from the map object
	// extracted by this rule before it is merged into the shared usage dict.
	//
	// Scope limitations — callers must be aware of two cases where exclusion
	// does not take effect:
	//   1. Scalar paths: when the resolved value is not a map[string]any (e.g. a
	//      number or string), this list is ignored entirely; there are no fields
	//      to exclude from a scalar.
	//   2. Multi-rule merges: exclusion is applied per-rule, not globally. If a
	//      second usage_root rule (without a matching ExcludeFields entry)
	//      introduces the same key into the merged dict, that key will appear in
	//      the final result. ExcludeFields is not a global access-log
	//      desensitization guarantee; it only prevents this rule's extracted
	//      object from contributing the listed keys.
	ExcludeFields []string
	// Source controls which request body the path is evaluated against.
	// "request" reads from the upstream-sent request root; empty or "response"
	// reads from the upstream response root (the default).
	Source string
}

// UsageRootRule describes one usage_root extraction rule in DSL/runtime.
type UsageRootRule = usageRootConfig

// extractUsageRootWithEvent builds the merged usage root object from matching
// usage_root rules. reqRoot is the upstream request body (used when
// source=request); respRoot is the upstream response body (default source).
func extractUsageRootWithEvent(event string, reqRoot, respRoot map[string]any, roots []usageRootConfig) map[string]any {
	if len(roots) == 0 {
		return nil
	}
	merged := map[string]any{}
	for _, rootCfg := range roots {
		if !matchesUsageEvent(event, rootCfg.Event, rootCfg.EventOptional) {
			continue
		}
		src := respRoot
		if strings.EqualFold(strings.TrimSpace(rootCfg.Source), "request") {
			src = reqRoot
		}
		if len(src) == 0 {
			continue
		}
		values, ok := jsonutil.GetValuesByPath(src, rootCfg.Path)
		if !ok {
			continue
		}
		for _, value := range values {
			obj, ok := value.(map[string]any)
			if !ok {
				// Scalar path: store under explicit key or derive key from last path segment.
				storeKey := rootCfg.Key
				if storeKey == "" {
					storeKey = lastScalarPathKey(rootCfg.Path)
				}
				if storeKey != "" {
					mergeUsageRootPreferNonZero(merged, map[string]any{storeKey: value})
				}
				continue
			}
			obj = cloneUsageRootValueWithExcludedFields(obj, rootCfg.ExcludeFields)
			if rootCfg.Key != "" {
				// Keyed merge: preserve the sub-object under its own name rather than
				// flattening its fields into the usage root dict.
				existing, hasExisting := merged[rootCfg.Key]
				if existingMap, ok := existing.(map[string]any); ok && hasExisting {
					mergeUsageRootPreferNonZero(existingMap, obj)
				} else {
					merged[rootCfg.Key] = obj
				}
				continue
			}
			mergeUsageRootPreferNonZero(merged, obj)
		}
	}
	if len(merged) == 0 {
		return nil
	}
	return merged
}

// lastScalarPathKey returns the bare field name from the last segment of a
// $.a.b.c style path, for use when the resolved value is a scalar rather than
// an object.  Returns "" for the root path "$" or for paths with brackets.
func lastScalarPathKey(path string) string {
	trimmed := strings.TrimSpace(path)
	if !strings.HasPrefix(trimmed, "$.") {
		return ""
	}
	after := trimmed[2:]
	if idx := strings.LastIndex(after, "."); idx >= 0 {
		after = after[idx+1:]
	}
	if idx := strings.IndexByte(after, '['); idx >= 0 {
		after = after[:idx]
	}
	return strings.TrimSpace(after)
}

func cloneUsageRootValueWithExcludedFields(obj map[string]any, fields []string) map[string]any {
	if len(obj) == 0 {
		return nil
	}
	out := cloneUsageRootValue(obj)
	for _, field := range fields {
		field = strings.TrimSpace(field)
		if field == "" {
			continue
		}
		delete(out, field)
	}
	return out
}

func mergeUsageRootPreferNonZero(dst, src map[string]any) {
	for key, next := range src {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		if current, ok := dst[key]; ok {
			currentMap, currentIsMap := current.(map[string]any)
			nextMap, nextIsMap := next.(map[string]any)
			if currentIsMap && nextIsMap {
				mergeUsageRootPreferNonZero(currentMap, nextMap)
				continue
			}
			if usageRootValueShouldReplace(current, next) {
				dst[key] = next
			}
			continue
		}
		dst[key] = next
	}
}

func usageRootValueShouldReplace(current, next any) bool {
	return usageRootValueIsEmpty(current) && !usageRootValueIsEmpty(next)
}

func usageRootValueIsEmpty(v any) bool {
	if v == nil {
		return true
	}
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t) == ""
	case bool:
		return !t
	case map[string]any:
		return len(t) == 0
	case []any:
		return len(t) == 0
	default:
		if n, ok := usageFlatFieldInt(v); ok {
			return n == 0
		}
		return false
	}
}

func mergeUsageRootLatestNonZero(dst, src map[string]any) {
	for key, next := range src {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		if current, ok := dst[key]; ok {
			currentMap, currentIsMap := current.(map[string]any)
			nextMap, nextIsMap := next.(map[string]any)
			if currentIsMap && nextIsMap {
				mergeUsageRootLatestNonZero(currentMap, nextMap)
				continue
			}
			if !usageRootValueIsEmpty(next) || usageRootValueIsEmpty(current) {
				dst[key] = next
			}
			continue
		}
		dst[key] = next
	}
}

// matchesUsageEvent reports whether current matches the expected event specifier.
// expected may be pipe-separated (e.g. "message_delta|message_stop") to list
// several equivalent event names. When expected is empty the rule is a wildcard
// and always returns true regardless of current — callers that use this function
// to test whether a specific event name has been explicitly configured must guard
// on expected != "" before calling, otherwise empty-event (any-event) rules will
// match every candidate.
func matchesUsageEvent(current, expected string, optional bool) bool {
	expected = strings.TrimSpace(expected)
	if expected == "" {
		return true
	}
	current = strings.TrimSpace(current)
	if current == "" && optional {
		return true
	}
	for _, part := range strings.Split(expected, "|") {
		if strings.EqualFold(strings.TrimSpace(part), current) {
			return true
		}
	}
	return false
}

func cloneUsageRootConfigs(roots []usageRootConfig) []usageRootConfig {
	if len(roots) == 0 {
		return nil
	}
	out := make([]usageRootConfig, len(roots))
	for i, root := range roots {
		out[i] = root
		if len(root.ExcludeFields) > 0 {
			out[i].ExcludeFields = append([]string(nil), root.ExcludeFields...)
		}
	}
	return out
}

func cloneUsageRootValue(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		if child, ok := v.(map[string]any); ok {
			out[k] = cloneUsageRootValue(child)
			continue
		}
		out[k] = v
	}
	return out
}
