package dslconfig

import (
	"bytes"
	"slices"
	"strings"

	"github.com/r9s-ai/open-next-router/onr-core/pkg/dslmeta"
	"github.com/r9s-ai/open-next-router/onr-core/pkg/ssemetrics"
)

// StreamMetricsAggregator aggregates best-effort metrics from SSE "data:" JSON payloads.
//
// Semantics (aligned with next-router requirements):
//   - usage:
//   - For Anthropic SSE, token fields may appear in different events; we keep the latest positive
//     value per field and build a final usage snapshot.
//   - For other modes (openai/gemini/custom), we merge per-field as well: a 0 value in a later
//     event is treated as "missing" and MUST NOT overwrite a previously known positive value.
//   - finish_reason: take the first non-empty finish_reason.
//
// This is a pure pkg utility (no HTTP/Gin dependency) and can be shared by ONR and next-router.
type StreamMetricsAggregator struct {
	meta      *dslmeta.Meta
	usageCfg  *UsageExtractConfig
	finishCfg *FinishReasonExtractConfig
	extract   streamUsageExtractFunc
	finalCfg  *UsageExtractConfig

	inputIncludesCache  bool
	maxFreshInputTokens int

	// merged usage snapshot across SSE events
	lastUsage        *Usage
	lastCachedTokens int
	mergedUsageRoot  map[string]any

	// finish reason (first non-empty)
	finishReason string
}

type streamUsageExtractFunc func(event string, respRoot map[string]any) (*Usage, int, error)

// NewStreamMetricsAggregator returns a non-nil aggregator.
func NewStreamMetricsAggregator(meta *dslmeta.Meta, usageCfg *UsageExtractConfig, finishCfg *FinishReasonExtractConfig) *StreamMetricsAggregator {
	var finalCfg *UsageExtractConfig
	var fullCfg *UsageExtractConfig
	if usageCfg != nil {
		compiled := prepareUsageExtractConfig(*usageCfg)
		fullCfg = &compiled
		usageCfg = &compiled
		streamCfg, final := splitStreamUsageConfig(meta, *usageCfg)
		usageCfg = &streamCfg
		if len(final.facts) > 0 {
			finalCfg = &final
		}
	}
	return &StreamMetricsAggregator{
		meta:               meta,
		usageCfg:           usageCfg,
		finishCfg:          finishCfg,
		extract:            newStreamUsageExtractFunc(meta, usageCfg),
		finalCfg:           finalCfg,
		inputIncludesCache: usageConfigInputIncludesCache(meta, fullCfg),
	}
}

// OnSSEDataJSON requires a valid StreamMetricsAggregator receiver.
func (a *StreamMetricsAggregator) OnSSEDataJSON(payload []byte) error {
	return a.OnSSEEventDataJSON("", payload)
}

// OnSSEEventDataJSON requires a valid StreamMetricsAggregator receiver.
func (a *StreamMetricsAggregator) OnSSEEventDataJSON(event string, payload []byte) error {
	payload = bytes.TrimSpace(payload)
	if len(payload) == 0 || bytes.Equal(payload, []byte("[DONE]")) {
		return nil
	}

	root, ok := parseJSONObject(payload)
	if !ok {
		return nil
	}

	// Some SSE streams (e.g. OpenAI Responses API / codex) emit only "data:" lines without
	// "event:" names. When no SSE event name is present, promote the "type" field to the
	// event identifier — but only when the type value matches a configured event name.
	// Generic payload labels (e.g. "response") that do not match any rule must NOT be
	// promoted: doing so would turn event="" into a non-empty, non-matching event, which
	// breaks event_optional=true rules that rely on currentEvent=="" to fire.
	if strings.TrimSpace(event) == "" {
		if t, ok := root["type"].(string); ok {
			if candidate := strings.TrimSpace(t); candidate != "" && a.isKnownSSEEventName(candidate) {
				event = candidate
			}
		}
	}

	// finish_reason: first non-empty
	if a.finishReason == "" && a.finishCfg != nil && (strings.TrimSpace(a.finishCfg.Mode) != "" || a.finishCfg.hasFinishReasonPath()) {
		if v, err := extractFinishReasonFromRootWithEvent(a.meta, a.finishCfg, event, root); err == nil {
			if v != "" {
				a.finishReason = v
			}
		}
	}

	if a.usageCfg == nil {
		return nil
	}
	mode := strings.ToLower(strings.TrimSpace(a.usageCfg.Mode))
	if mode == "" {
		return nil
	}
	a.mergeUsageRootForEvent(event, root)

	if u, cachedTokens, err := a.extract(event, root); err == nil {
		if u == nil || isAllZeroUsage(u) {
			return nil
		}
		a.recordFreshInputTokens(u)
		// Merge semantics: do not allow 0 to overwrite a previously known value.
		if a.lastUsage == nil {
			a.lastUsage = u
		} else {
			mergeUsagePreferNonZero(a.lastUsage, u)
		}
		a.recomputeMergedInputTokens()
		if cachedTokens > 0 {
			a.lastCachedTokens = cachedTokens
		}
		// For anthropic/custom split-stream usage, recompute total from the merged fields unless
		// custom mode explicitly provides TotalTokensExpr.
		if shouldRecomputeMergedTotal(*a.usageCfg) && a.lastUsage != nil {
			normalizeUsageFields(a.lastUsage)
			a.lastUsage.TotalTokens = a.lastUsage.InputTokens + a.lastUsage.OutputTokens
		}
	}
	return nil
}

// isKnownSSEEventName reports whether candidate matches at least one event name
// configured in the finish or usage rules. Used to gate the $.type promotion so
// that unrecognized type values (e.g. "response") do not displace the empty event
// name and prevent event_optional=true rules from firing.
// candidate must be non-empty and already trimmed.
// isKnownSSEEventName requires a valid StreamMetricsAggregator receiver.
func (a *StreamMetricsAggregator) isKnownSSEEventName(candidate string) bool {
	if a.finishCfg != nil && a.finishCfg.isKnownEventName(candidate) {
		return true
	}
	if a.usageCfg != nil {
		for _, fact := range a.usageCfg.facts {
			if fact.Event == "" {
				continue
			}
			for _, part := range strings.Split(fact.Event, "|") {
				if strings.EqualFold(strings.TrimSpace(part), candidate) {
					return true
				}
			}
		}
	}
	return false
}

// OnSSETail parses a text/event-stream buffer and feeds each "data:" JSON payload into the aggregator.
// OnSSETail requires a valid StreamMetricsAggregator receiver.
func (a *StreamMetricsAggregator) OnSSETail(sse []byte) {
	tap := ssemetrics.NewTap(ssemetrics.WithEventDataHandler(a))
	if tap == nil {
		return
	}
	_, _ = tap.Write(sse)
	tap.Finish()
}

// Result returns aggregated metrics.
//
// - usageOk: true when non-zero upstream usage is available.
// - cachedTokens: only meaningful when usageOk is true.
// Result requires a valid StreamMetricsAggregator receiver.
func (a *StreamMetricsAggregator) Result() (usage *Usage, cachedTokens int, finishReason string, usageOk bool) {
	finishReason = strings.TrimSpace(a.finishReason)

	a.applyFinalUsageFacts()
	if a.lastUsage == nil || isAllZeroUsage(a.lastUsage) {
		return nil, 0, finishReason, false
	}
	a.recomputeMergedInputTokens()
	normalizeUsageFields(a.lastUsage)
	if a.usageCfg != nil && shouldRecomputeMergedTotal(*a.usageCfg) {
		a.lastUsage.TotalTokens = a.lastUsage.InputTokens + a.lastUsage.OutputTokens
	}
	return a.lastUsage, a.lastCachedTokens, finishReason, true
}

func (a *StreamMetricsAggregator) mergeUsageRootForEvent(event string, respRoot map[string]any) {
	if a.usageCfg == nil || len(a.usageCfg.usageRoots) == 0 {
		return
	}
	reqRoot := requestRootFromMeta(a.meta)
	usageRoot := extractUsageRootWithEvent(event, reqRoot, respRoot, a.usageCfg.usageRoots)
	if len(usageRoot) == 0 {
		return
	}
	if a.mergedUsageRoot == nil {
		a.mergedUsageRoot = map[string]any{}
	}
	mergeUsageRootLatestNonZero(a.mergedUsageRoot, usageRoot)
}

func (a *StreamMetricsAggregator) applyFinalUsageFacts() {
	if a.finalCfg == nil || len(a.mergedUsageRoot) == 0 {
		return
	}
	reqRoot := requestRootFromMeta(a.meta)
	derivedRoot := derivedRootFromMeta(a.meta)
	u, cachedTokens := extractCustomUsageFromMergedUsageRoot(reqRoot, a.mergedUsageRoot, derivedRoot, *a.finalCfg)
	if u == nil || isAllZeroUsage(u) {
		return
	}
	a.recordFreshInputTokens(u)
	if a.lastUsage == nil {
		a.lastUsage = u
	} else {
		mergeUsagePreferNonZero(a.lastUsage, u)
	}
	if cachedTokens > 0 {
		a.lastCachedTokens = cachedTokens
	}
}

func isAllZeroUsage(u *Usage) bool {
	if u == nil {
		return true
	}
	if u.InputTokens != 0 || u.OutputTokens != 0 || u.TotalTokens != 0 {
		return false
	}
	if u.InputTokenDetails != nil && (u.InputTokenDetails.CachedTokens != 0 || u.InputTokenDetails.CacheWriteTokens != 0) {
		return false
	}
	if hasNonZeroUsageFlatFields(u.FlatFields) {
		return false
	}
	return true
}

func mergeUsagePreferNonZero(dst *Usage, src *Usage) {
	if dst == nil || src == nil {
		return
	}
	if src.InputTokens > 0 {
		dst.InputTokens = src.InputTokens
	}
	if src.OutputTokens > 0 {
		dst.OutputTokens = src.OutputTokens
	}
	if src.PromptTokens > 0 {
		dst.PromptTokens = src.PromptTokens
	}
	if src.CompletionTokens > 0 {
		dst.CompletionTokens = src.CompletionTokens
	}

	// Only accept total tokens from an event when it is likely a full snapshot:
	// - total-only snapshot (no split fields)
	// - or both sides are present in that event.
	if src.TotalTokens > 0 {
		hasSplit := src.InputTokens > 0 || src.OutputTokens > 0 || src.PromptTokens > 0 || src.CompletionTokens > 0
		hasBothSides := (src.InputTokens > 0 && src.OutputTokens > 0) || (src.PromptTokens > 0 && src.CompletionTokens > 0)
		if !hasSplit || hasBothSides {
			dst.TotalTokens = src.TotalTokens
		}
	}

	if src.InputTokenDetails != nil {
		if dst.InputTokenDetails == nil {
			dst.InputTokenDetails = &ResponseTokenDetails{}
		}
		if src.InputTokenDetails.CachedTokens > 0 {
			dst.InputTokenDetails.CachedTokens = src.InputTokenDetails.CachedTokens
		}
		if src.InputTokenDetails.CacheWriteTokens > 0 {
			dst.InputTokenDetails.CacheWriteTokens = src.InputTokenDetails.CacheWriteTokens
		}
	}
	mergeUsageFlatFieldsPreferNonZero(dst, src)
	mergeUsageDebugFactsPreferNonZero(dst, src)
	if len(src.UsageRoot) > 0 {
		dst.UsageRoot = cloneUsageRootValue(src.UsageRoot)
	}

	normalizeUsageFields(dst)
}

func (a *StreamMetricsAggregator) recordFreshInputTokens(u *Usage) {
	if !a.inputIncludesCache || u == nil {
		return
	}
	fresh := u.InputTokens
	if u.InputTokenDetails != nil {
		fresh -= u.InputTokenDetails.CachedTokens
		fresh -= u.InputTokenDetails.CacheWriteTokens
	}
	if fresh > a.maxFreshInputTokens {
		a.maxFreshInputTokens = fresh
	}
}

func (a *StreamMetricsAggregator) recomputeMergedInputTokens() {
	if !a.inputIncludesCache || a.lastUsage == nil {
		return
	}
	total := a.maxFreshInputTokens
	if a.lastUsage.InputTokenDetails != nil {
		total += a.lastUsage.InputTokenDetails.CachedTokens
		total += a.lastUsage.InputTokenDetails.CacheWriteTokens
	}
	if total > 0 {
		a.lastUsage.InputTokens = total
		a.lastUsage.PromptTokens = total
	}
}

func usageConfigInputIncludesCache(meta *dslmeta.Meta, cfg *UsageExtractConfig) bool {
	if cfg == nil {
		return false
	}
	compiled := compileUsageExtractConfig(meta, *cfg)
	if normalizeUsageMode(compiled.Mode) != usageModeCustom {
		return false
	}
	inputRules := map[string]struct{}{}
	for _, fact := range compiled.facts {
		if normalizeUsageFactKey(fact.Dimension, fact.Unit) != (usageFactKey{Dimension: "input", Unit: "token"}) {
			continue
		}
		inputRules[usageFactMergeSignature(fact)] = struct{}{}
	}
	if len(inputRules) == 0 {
		return false
	}
	for _, fact := range compiled.facts {
		key := normalizeUsageFactKey(fact.Dimension, fact.Unit)
		if key != (usageFactKey{Dimension: "cache_read", Unit: "token"}) &&
			key != (usageFactKey{Dimension: "cache_write", Unit: "token"}) {
			continue
		}
		if _, ok := inputRules[usageFactMergeSignature(fact)]; ok {
			return true
		}
	}
	return false
}

func usageFactMergeSignature(fact usageFactConfig) string {
	expr := ""
	if fact.Expr != nil {
		expr = fact.Expr.String()
	}
	return strings.Join([]string{
		strings.TrimSpace(fact.Source),
		strings.TrimSpace(fact.Event),
		strings.TrimSpace(fact.Path),
		strings.TrimSpace(fact.CountPath),
		strings.TrimSpace(fact.SumPath),
		expr,
		strings.TrimSpace(fact.Type),
		strings.TrimSpace(fact.Status),
	}, "|")
}

func shouldRecomputeMergedTotal(cfg UsageExtractConfig) bool {
	return strings.EqualFold(strings.TrimSpace(cfg.Mode), usageModeCustom) && cfg.TotalTokensExpr == nil
}

func splitStreamUsageConfig(meta *dslmeta.Meta, cfg UsageExtractConfig) (UsageExtractConfig, UsageExtractConfig) {
	compiled := compileUsageExtractConfig(meta, cfg)
	if normalizeUsageMode(compiled.Mode) != usageModeCustom || len(compiled.usageRoots) == 0 {
		return compiled, UsageExtractConfig{}
	}
	streamCfg := filterUsageFactConfigForStream(compiled, func(fact usageFactConfig) bool {
		return !usageFactReadsUsageRoot(fact, true)
	})
	finalCfg := filterUsageFactConfigForStream(compiled, func(fact usageFactConfig) bool {
		return usageFactReadsUsageRoot(fact, true)
	})
	return streamCfg, finalCfg
}

func newStreamUsageExtractFunc(meta *dslmeta.Meta, cfg *UsageExtractConfig) streamUsageExtractFunc {
	if cfg == nil {
		return func(string, map[string]any) (*Usage, int, error) {
			return nil, 0, nil
		}
	}
	compiled := compileUsageExtractConfig(meta, *cfg)
	return func(event string, respRoot map[string]any) (*Usage, int, error) {
		reqRoot := requestRootFromMeta(meta)
		derivedRoot := derivedRootFromMeta(meta)
		return extractUsageFromRootsWithEvent(meta, event, compiled, reqRoot, respRoot, derivedRoot)
	}
}

func normalizeUsageFields(u *Usage) {
	if u == nil {
		return
	}
	// Normalize legacy OpenAI fields.
	if u.InputTokens == 0 && u.PromptTokens > 0 {
		u.InputTokens = u.PromptTokens
	}
	if u.OutputTokens == 0 && u.CompletionTokens > 0 {
		u.OutputTokens = u.CompletionTokens
	}
	if u.PromptTokens == 0 && u.InputTokens > 0 {
		u.PromptTokens = u.InputTokens
	}
	if u.CompletionTokens == 0 && u.OutputTokens > 0 {
		u.CompletionTokens = u.OutputTokens
	}
	if u.TotalTokens == 0 && (u.InputTokens > 0 || u.OutputTokens > 0) {
		u.TotalTokens = u.InputTokens + u.OutputTokens
	}
}

func mergeUsageFlatFieldsPreferNonZero(dst *Usage, src *Usage) {
	if dst == nil || src == nil || len(src.FlatFields) == 0 {
		return
	}
	if dst.FlatFields == nil {
		dst.FlatFields = map[string]any{}
	}
	for k, v := range src.FlatFields {
		if strings.TrimSpace(k) == "" {
			continue
		}
		if current, ok := dst.FlatFields[k]; ok {
			currentInt, currentIsNumber := usageFlatFieldInt(current)
			nextInt, nextIsNumber := usageFlatFieldInt(v)
			if currentIsNumber && nextIsNumber {
				if nextInt > 0 || currentInt == 0 {
					dst.FlatFields[k] = nextInt
				}
				continue
			}
		}
		dst.FlatFields[k] = v
	}
}

func mergeUsageDebugFactsPreferNonZero(dst *Usage, src *Usage) {
	if dst == nil || src == nil || len(src.DebugFacts) == 0 {
		return
	}
	if dst.DebugFacts == nil {
		dst.DebugFacts = make([]UsageFact, 0, len(src.DebugFacts))
	}
	indexByKey := make(map[string]int, len(dst.DebugFacts))
	for i, fact := range dst.DebugFacts {
		indexByKey[usageFactDebugMergeKey(fact)] = i
	}
	for _, fact := range src.DebugFacts {
		key := usageFactDebugMergeKey(fact)
		if idx, ok := indexByKey[key]; ok {
			if fact.Quantity > 0 || dst.DebugFacts[idx].Quantity == 0 {
				dst.DebugFacts[idx] = cloneUsageFactForMerge(fact)
			}
			continue
		}
		indexByKey[key] = len(dst.DebugFacts)
		dst.DebugFacts = append(dst.DebugFacts, cloneUsageFactForMerge(fact))
	}
}

func usageFactDebugMergeKey(fact UsageFact) string {
	key := normalizeUsageFactKey(fact.Dimension, fact.Unit)
	parts := []string{
		key.Dimension,
		key.Unit,
		strings.TrimSpace(fact.Source),
		strings.TrimSpace(fact.Path),
		strings.TrimSpace(fact.CountPath),
		strings.TrimSpace(fact.SumPath),
		strings.TrimSpace(fact.Expr),
		strings.TrimSpace(fact.Type),
		strings.TrimSpace(fact.Status),
	}
	if fact.Fallback {
		parts = append(parts, "fallback")
	} else {
		parts = append(parts, "primary")
	}
	if strings.TrimSpace(fact.Event) != "" {
		parts = append(parts, strings.TrimSpace(fact.Event))
	}
	if fact.EventOptional {
		parts = append(parts, "event_optional")
	}
	if len(fact.Attributes) == 0 {
		return strings.Join(parts, "|")
	}
	attrKeys := make([]string, 0, len(fact.Attributes))
	for k := range fact.Attributes {
		attrKeys = append(attrKeys, k)
	}
	// Stable merge key regardless of attribute declaration order.
	slices.Sort(attrKeys)
	for _, k := range attrKeys {
		parts = append(parts, strings.TrimSpace(k), strings.TrimSpace(fact.Attributes[k]))
	}
	return strings.Join(parts, "|")
}

func cloneUsageFactForMerge(fact UsageFact) UsageFact {
	out := fact
	if len(fact.Attributes) == 0 {
		return out
	}
	out.Attributes = make(map[string]string, len(fact.Attributes))
	for k, v := range fact.Attributes {
		out.Attributes[k] = v
	}
	return out
}

func hasNonZeroUsageFlatFields(fields map[string]any) bool {
	for _, v := range fields {
		if n, ok := usageFlatFieldInt(v); ok && n != 0 {
			return true
		}
	}
	return false
}

func usageFlatFieldInt(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int8:
		return int(n), true
	case int16:
		return int(n), true
	case int32:
		return int(n), true
	case int64:
		return int(n), true
	case uint:
		return int(n), true
	case uint8:
		return int(n), true
	case uint16:
		return int(n), true
	case uint32:
		return int(n), true
	case uint64:
		return int(n), true
	case float32:
		return int(n), true
	case float64:
		return int(n), true
	default:
		return 0, false
	}
}
