package onrserver

import (
	"context"
	"log"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/r9s-ai/open-next-router/onr/internal/meterry"
	"github.com/r9s-ai/open-next-router/onr/internal/proxy"
	"github.com/r9s-ai/open-next-router/pkg/config"
)

// enqueueBillingEvent constructs and enqueues a Meterry billing event from the proxy result.
// No-ops when cfg or sink is nil, sink is not enabled, c or res is nil, or no billable
// subject ID can be resolved. cfg.Meterry.OnlyBillableSuccess skips non-2xx responses.
// The nil checks allow callers to omit any of cfg, sink, c or res.
func enqueueBillingEvent(cfg *config.Config, sink *meterry.Client, c *gin.Context, res *proxy.Result) {
	if cfg == nil || sink == nil || !sink.Enabled() || c == nil || res == nil {
		return
	}
	if cfg.Meterry.OnlyBillableSuccess != nil && *cfg.Meterry.OnlyBillableSuccess && (res.Status < 200 || res.Status >= 300) {
		return
	}
	rid := strings.TrimSpace(c.GetString("X-Onr-Request-Id"))
	if rid == "" {
		rid = strings.TrimSpace(c.GetString("X-Request-Id"))
	}
	subjectID := strings.TrimSpace(c.GetString("onr.auth_subject_id"))
	if subjectID == "" {
		subjectID = strings.TrimSpace(cfg.Meterry.FallbackSubjectID)
	}
	if subjectID == "" {
		return
	}
	var appname string
	if c.Request != nil {
		appname = c.GetHeader("appname")
	}
	event := meterry.NewEvent(
		rid,
		res.Provider,
		res.API,
		res.Model,
		res.Stream,
		res.Status,
		res.UsageStage,
		res.Usage,
		cfg.Meterry.SubjectType,
		subjectID,
		appname,
		pricingHints(res.Cost),
	)
	if err := sink.Enqueue(event); err != nil {
		// Billing is deliberately best-effort for the request path. The sink owns
		// retryable delivery once the event is durably queued.
		return
	}
}

// enforceBillingBalance checks whether the authenticated subject has sufficient balance.
// Returns true (allow) when enforcement is not configured, sink is disabled, or no subject ID is present.
// Writes a 402 or 503 JSON error to c on failure and returns false.
// cfg, sink, and c must be non-nil when enforcement is active; requestIDHeaderKey is used verbatim.
func enforceBillingBalance(cfg *config.Config, sink *meterry.Client, c *gin.Context, requestIDHeaderKey string) bool {
	if cfg == nil || sink == nil || !cfg.Meterry.BalanceEnforcement.Enabled || !sink.BalanceEnabled() || c == nil {
		return true
	}
	subjectID := strings.TrimSpace(c.GetString("onr.auth_subject_id"))
	if subjectID == "" {
		return true
	}
	subjectType := strings.TrimSpace(cfg.Meterry.SubjectType)
	// CheckBalance forwards these values to Meterry on a cache miss.
	// Normalize them here so the lookup and cache use the same identity.
	allowed, err := sink.CheckBalance(requestContext(c), subjectType, subjectID)
	if err != nil {
		if strings.EqualFold(strings.TrimSpace(cfg.Meterry.BalanceEnforcement.FailureMode), "open") {
			log.Printf("[ONR] WARN | meterry | balance lookup failed, allowing request | subject=%s/%s error=%v", subjectType, subjectID, err)
			return true
		}
		writeOpenAIErrorWithStatus(c, requestIDHeaderKey, 503, "billing_error", "billing_unavailable", "billing balance service is unavailable")
		return false
	}
	if !allowed {
		writeOpenAIErrorWithStatus(c, requestIDHeaderKey, 402, "billing_error", "insufficient_balance", "account balance is insufficient")
		return false
	}
	return true
}

// requestContext returns the HTTP request context from c when available,
// falling back to context.Background(). c may be nil.
func requestContext(c *gin.Context) context.Context {
	if c != nil && c.Request != nil {
		return c.Request.Context()
	}
	return context.Background()
}

// pricingHints converts a cost map (from proxy.Result.Cost) into the Meterry pricing-hints format.
// Keys "price_input", "price_output", "price_cache_read", and "price_cache_write" are used;
// only positive numeric values are included. cost may be nil; returns nil when empty or no hints.
func pricingHints(cost map[string]any) map[string]any {
	if len(cost) == 0 {
		return nil
	}
	unit := numberOr(cost["cost_rate_unit"], 1000000)
	currency := "USD"
	if v, ok := cost["cost_unit"].(string); ok && strings.TrimSpace(v) != "" {
		currency = strings.ToUpper(strings.TrimSpace(v))
	}
	out := map[string]any{}
	for metric, key := range map[string]string{
		"input_tokens":       "price_input",
		"output_tokens":      "price_output",
		"cache_read_tokens":  "price_cache_read",
		"cache_write_tokens": "price_cache_write",
	} {
		if price, ok := cost[key]; ok && numberPositive(price) {
			out[metric] = map[string]any{"unit_price": price, "pricing_unit": unit, "currency": currency}
		}
	}
	if v, ok := out["input_tokens"]; ok {
		out["prompt_tokens"] = v
	}
	if v, ok := out["output_tokens"]; ok {
		out["completion_tokens"] = v
	}
	if v, ok := out["cache_read_tokens"]; ok {
		out["cached_tokens"] = v
	}
	return out
}

// numberPositive reports whether v is a numeric type with a positive (> 0) value.
// Only int, int64, and float64 are recognized; all other types return false.
func numberPositive(v any) bool {
	switch n := v.(type) {
	case int:
		return n > 0
	case int64:
		return n > 0
	case float64:
		return n > 0
	default:
		return false
	}
}

// numberOr returns v when it is a positive number, otherwise returns fallback.
func numberOr(v any, fallback int) any {
	if numberPositive(v) {
		return v
	}
	return fallback
}
