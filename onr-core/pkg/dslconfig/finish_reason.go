package dslconfig

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/r9s-ai/open-next-router/onr-core/pkg/dslmeta"
	"github.com/r9s-ai/open-next-router/onr-core/pkg/jsonutil"
	"github.com/r9s-ai/open-next-router/onr-core/pkg/ssemetrics"
)

type FinishReasonExtractConfig struct {
	Mode             string
	FinishReasonPath string
	paths            []finishReasonPathConfig
}

type finishReasonPathConfig struct {
	Path          string
	Fallback      bool
	Event         string
	EventOptional bool
}

type ProviderFinishReason struct {
	Defaults FinishReasonExtractConfig
	Matches  []MatchFinishReason
}

type MatchFinishReason struct {
	API    string
	Stream *bool

	Extract FinishReasonExtractConfig
}

// Select requires a non-nil meta and a valid ProviderFinishReason receiver.
func (p *ProviderFinishReason) Select(meta *dslmeta.Meta) (*FinishReasonExtractConfig, bool) {
	// match overrides
	for _, m := range p.Matches {
		if m.API != "" && m.API != strings.TrimSpace(meta.API) {
			continue
		}
		if m.Stream != nil && *m.Stream != meta.IsStream {
			continue
		}
		cfg := mergeFinishReasonConfig(p.Defaults, m.Extract)
		if cfg.Mode == "" && !cfg.hasFinishReasonPath() {
			return nil, false
		}
		return &cfg, true
	}
	// defaults
	if p.Defaults.Mode == "" && !p.Defaults.hasFinishReasonPath() {
		return nil, false
	}
	cfg := p.Defaults
	return &cfg, true
}

func mergeFinishReasonConfig(base, override FinishReasonExtractConfig) FinishReasonExtractConfig {
	out := base
	if len(base.paths) > 0 {
		out.paths = append([]finishReasonPathConfig(nil), base.paths...)
	}
	if override.Mode != "" {
		out.Mode = override.Mode
	}
	if len(override.paths) > 0 {
		out.paths = append([]finishReasonPathConfig(nil), override.paths...)
		out.FinishReasonPath = override.paths[len(override.paths)-1].Path
	} else if override.FinishReasonPath != "" {
		out.paths = nil
		out.FinishReasonPath = override.FinishReasonPath
	}
	return out
}

// addFinishReasonPath requires a valid FinishReasonExtractConfig receiver.
// cfg must not be nil.
func (cfg *FinishReasonExtractConfig) addFinishReasonPath(path string, fallback bool) {
	cfg.addFinishReasonPathRule(path, fallback, "", false)
}

// addFinishReasonPathRule requires a valid FinishReasonExtractConfig receiver.
// cfg must not be nil.
func (cfg *FinishReasonExtractConfig) addFinishReasonPathRule(path string, fallback bool, event string, eventOptional bool) {
	cfg.FinishReasonPath = path
	cfg.paths = append(cfg.paths, finishReasonPathConfig{
		Path:          path,
		Fallback:      fallback,
		Event:         strings.TrimSpace(event),
		EventOptional: eventOptional,
	})
}

// hasFinishReasonPath requires a valid FinishReasonExtractConfig receiver.
// cfg must not be nil.
func (cfg *FinishReasonExtractConfig) hasFinishReasonPath() bool {
	return len(cfg.finishReasonPathConfigs()) > 0
}

// hasConfiguredEventName reports whether candidate (already trimmed, non-empty) matches
// any event name explicitly configured in a path rule. Pipe-separated rule events such as
// "message_delta|message_stop" are split and tested individually via matchesUsageEvent.
// Rules with an empty event field (wildcard — fire for any event) are skipped so they
// cannot trigger type promotion for every candidate.
// hasConfiguredEventName requires a valid FinishReasonExtractConfig receiver.
// cfg must not be nil.
func (cfg *FinishReasonExtractConfig) hasConfiguredEventName(candidate string) bool {
	for _, rule := range cfg.finishReasonPathConfigs() {
		if rule.Event != "" && matchesUsageEvent(candidate, rule.Event, false) {
			return true
		}
	}
	return false
}

// finishReasonPathConfigs requires a valid FinishReasonExtractConfig receiver.
// cfg must not be nil.
func (cfg *FinishReasonExtractConfig) finishReasonPathConfigs() []finishReasonPathConfig {
	if len(cfg.paths) > 0 {
		return append([]finishReasonPathConfig(nil), cfg.paths...)
	}
	path := strings.TrimSpace(cfg.FinishReasonPath)
	if path == "" {
		return nil
	}
	return []finishReasonPathConfig{{Path: path}}
}

// ExtractFinishReason extracts finish_reason from a JSON response (best-effort).
// Returns empty string when it cannot be extracted.
// ExtractFinishReason requires a selected FinishReasonExtractConfig.
func ExtractFinishReason(meta *dslmeta.Meta, cfg *FinishReasonExtractConfig, respBody []byte) (string, error) {
	if cfg.hasEventScopedPath() {
		if v, ok := extractFinishReasonFromSSE(meta, cfg, respBody); ok {
			return v, nil
		}
	}

	var obj any
	if err := json.Unmarshal(respBody, &obj); err != nil {
		return "", fmt.Errorf("invalid json: %w", err)
	}
	root, _ := obj.(map[string]any)
	if root == nil {
		return "", nil
	}
	return ExtractFinishReasonObject(meta, cfg, root)
}

// ExtractFinishReasonObject extracts finish_reason from a decoded JSON object (best-effort).
// Returns empty string when it cannot be extracted.
// ExtractFinishReasonObject requires a selected FinishReasonExtractConfig and is intended
// for non-stream callers that already have a decoded response object.
func ExtractFinishReasonObject(meta *dslmeta.Meta, cfg *FinishReasonExtractConfig, root map[string]any) (string, error) {
	if root == nil {
		return "", nil
	}
	return extractFinishReasonFromRoot(meta, cfg, root)
}

// hasEventScopedPath requires a valid FinishReasonExtractConfig receiver.
// cfg must not be nil.
func (cfg *FinishReasonExtractConfig) hasEventScopedPath() bool {
	for _, rule := range cfg.finishReasonPathConfigs() {
		if rule.Event != "" {
			return true
		}
	}
	return false
}

func extractFinishReasonFromSSE(meta *dslmeta.Meta, cfg *FinishReasonExtractConfig, respBody []byte) (string, bool) {
	if !looksLikeSSE(respBody) {
		return "", false
	}
	handler := &finishReasonSSEHandler{
		meta: meta,
		cfg:  cfg,
	}
	tap := ssemetrics.NewTap(ssemetrics.WithEventDataHandler(handler))
	if tap == nil {
		return "", false
	}
	_, _ = tap.Write(respBody)
	tap.Finish()
	if !handler.seenEvent {
		return "", false
	}
	return handler.finishReason, true
}

func looksLikeSSE(body []byte) bool {
	trimmed := bytes.TrimSpace(body)
	return bytes.HasPrefix(trimmed, []byte("event:")) || bytes.HasPrefix(trimmed, []byte("data:"))
}

type finishReasonSSEHandler struct {
	meta         *dslmeta.Meta
	cfg          *FinishReasonExtractConfig
	finishReason string
	seenEvent    bool
}

// OnSSEEventDataJSON requires a valid finishReasonSSEHandler receiver.
// h must not be nil.
func (h *finishReasonSSEHandler) OnSSEEventDataJSON(event string, payload []byte) error {
	h.seenEvent = true
	if h.finishReason != "" {
		return nil
	}

	root, ok := parseJSONObject(payload)
	if !ok {
		return nil
	}

	// Some SSE streams (e.g. OpenAI Responses API / codex, or adapters that forward
	// Anthropic-protocol frames without "event:" lines) emit only "data:" lines. When no
	// SSE event name is present, promote the "type" field to the event identifier if it
	// looks like a qualified event name (contains a dot, e.g. "response.completed") OR
	// explicitly matches a configured rule's event name. Rule events may be pipe-separated
	// (e.g. "message_delta|message_stop"), so "message_delta" in $.type triggers promotion
	// when any rule carries that name. Plain generic labels matching neither criterion
	// (e.g. "response") are not promoted so that event_optional=true rules can still fire.
	if strings.TrimSpace(event) == "" {
		if t, ok := root["type"].(string); ok {
			if candidate := strings.TrimSpace(t); candidate != "" &&
				(strings.Contains(candidate, ".") || h.cfg.hasConfiguredEventName(candidate)) {
				event = candidate
			}
		}
	}

	if v, err := extractFinishReasonFromRootWithEvent(h.meta, h.cfg, event, root); err == nil {
		h.finishReason = strings.TrimSpace(v)
	}
	return nil
}

func extractFinishReasonFromRoot(meta *dslmeta.Meta, cfg *FinishReasonExtractConfig, root map[string]any) (string, error) {
	return extractFinishReasonFromRootWithEvent(meta, cfg, "", root)
}

// extractFinishReasonFromRootWithEvent requires a selected FinishReasonExtractConfig.
func extractFinishReasonFromRootWithEvent(meta *dslmeta.Meta, cfg *FinishReasonExtractConfig, event string, root map[string]any) (string, error) {
	_ = meta
	mode := normalizeFinishReasonMode(cfg.Mode)
	hasPaths := cfg.hasFinishReasonPath()

	if mode == "" && !hasPaths {
		return "", nil
	}

	if mode == "custom" {
		if !hasPaths {
			return "", nil
		}
		return extractFinishReasonByConfiguredPaths(root, cfg, event), nil
	}
	return "", fmt.Errorf("unsupported finish_reason_extract mode %q", cfg.Mode)
}

func extractFinishReasonByConfiguredPaths(root map[string]any, cfg *FinishReasonExtractConfig, event string) string {
	paths := cfg.finishReasonPathConfigs()
	if len(paths) == 0 {
		return ""
	}
	var fallback []finishReasonPathConfig
	for _, rule := range paths {
		if !finishReasonRuleMatchesEvent(rule, event) {
			continue
		}
		if rule.Fallback {
			fallback = append(fallback, rule)
			continue
		}
		if v := strings.TrimSpace(jsonutil.GetStringByPath(root, rule.Path)); v != "" {
			return v
		}
	}
	for _, rule := range fallback {
		if v := strings.TrimSpace(jsonutil.GetStringByPath(root, rule.Path)); v != "" {
			return v
		}
	}
	return ""
}

// finishReasonRuleMatchesEvent reports whether the current SSE event name satisfies the
// rule's event filter. Delegates to matchesUsageEvent so pipe-separated event lists
// (e.g. "message_delta|message_stop") are handled consistently with the usage side.
// An empty rule.Event is a wildcard that matches any event (including the empty string).
// rule.EventOptional additionally allows the rule to fire when no event name is present.
func finishReasonRuleMatchesEvent(rule finishReasonPathConfig, event string) bool {
	return matchesUsageEvent(event, rule.Event, rule.EventOptional)
}
