package logx

type AccessLogContextFieldSpec struct {
	CtxKey string
	LogKey string
}

var standardUsageContextFieldSpecs = []AccessLogContextFieldSpec{
	{CtxKey: "onr.usage_input_tokens", LogKey: "input_tokens"},
	{CtxKey: "onr.usage_output_tokens", LogKey: "output_tokens"},
	{CtxKey: "onr.usage_total_tokens", LogKey: "total_tokens"},
	{CtxKey: "onr.usage_cache_read_tokens", LogKey: "cache_read_tokens"},
	{CtxKey: "onr.usage_cache_write_tokens", LogKey: "cache_write_tokens"},
}

var costContextFieldSpecs = []AccessLogContextFieldSpec{
	{CtxKey: "onr.cost_total", LogKey: "cost_total"},
	{CtxKey: "onr.cost_input", LogKey: "cost_input"},
	{CtxKey: "onr.cost_output", LogKey: "cost_output"},
	{CtxKey: "onr.cost_cache_read", LogKey: "cost_cache_read"},
	{CtxKey: "onr.cost_cache_write", LogKey: "cost_cache_write"},
	{CtxKey: "onr.billable_input_tokens", LogKey: "billable_input_tokens"},
	{CtxKey: "onr.cost_multiplier", LogKey: "cost_multiplier"},
	{CtxKey: "onr.cost_model", LogKey: "cost_model"},
	{CtxKey: "onr.cost_channel", LogKey: "cost_channel"},
	{CtxKey: "onr.cost_unit", LogKey: "cost_unit"},
}

var trailingTokenFieldOrder = []string{
	"input_tokens",
	"output_tokens",
	"total_tokens",
	"cache_read_tokens",
	"cache_write_tokens",
	"billable_input_tokens",
	"cost_input",
	"cost_output",
	"cost_cache_read",
	"cost_cache_write",
	"cost_total",
}

var leadingAccessFieldOrder = []string{
	"api",
	"stream",
	"model",
	"request_id",
	"appname",
	"latency_ms",
	"provider",
	"provider_source",
	"usage_stage",
	"cost_channel",
	"cost_model",
	"cost_multiplier",
	"cost_unit",
	"upstream_status",
	"finish_reason",
	"ttft_ms",
	"tps",
}

var baseAccessLogContextFieldSpecs = []AccessLogContextFieldSpec{
	{CtxKey: "onr.provider", LogKey: "provider"},
	{CtxKey: "onr.provider_source", LogKey: "provider_source"},
	{CtxKey: "onr.api", LogKey: "api"},
	{CtxKey: "onr.stream", LogKey: "stream"},
	{CtxKey: "onr.model", LogKey: "model"},
	{CtxKey: "onr.usage_stage", LogKey: "usage_stage"},
	{CtxKey: "onr.upstream_status", LogKey: "upstream_status"},
	{CtxKey: "onr.upstream_request_id", LogKey: "upstream_request_id"},
	{CtxKey: "onr.finish_reason", LogKey: "finish_reason"},
	{CtxKey: "onr.ttft_ms", LogKey: "ttft_ms"},
	{CtxKey: "onr.tps", LogKey: "tps"},
}

var accessLogContextFieldSpecs = combineAccessLogContextFieldSpecs(
	baseAccessLogContextFieldSpecs,
	standardUsageContextFieldSpecs,
	costContextFieldSpecs,
)

var tokenFieldKeys = newFieldSet(trailingTokenFieldOrder)
var leadingAccessFieldKeys = newFieldSet(leadingAccessFieldOrder)
var standardUsageContextKeys = newContextKeySet(standardUsageContextFieldSpecs)
var costContextKeys = newContextKeySet(costContextFieldSpecs)
var fixedAccessFieldKeys = newFixedAccessFieldSet(accessLogContextFieldSpecs, tokenFieldKeys)
var allowedAccessLogVars = newAccessLogAllowedVarSet(accessLogContextFieldSpecs)

// AccessLogContextFieldSpecs returns a defensive copy of all registered
// access-log context field mappings (Gin context key → log key).
func AccessLogContextFieldSpecs() []AccessLogContextFieldSpec {
	out := make([]AccessLogContextFieldSpec, len(accessLogContextFieldSpecs))
	copy(out, accessLogContextFieldSpecs)
	return out
}

// StandardUsageContextKey looks up the Gin context key for a usage log key.
// logKey should not have surrounding spaces.
func StandardUsageContextKey(logKey string) (string, bool) {
	ctxKey, ok := standardUsageContextKeys[logKey]
	return ctxKey, ok
}

// CostContextKey looks up the Gin context key for a cost log key.
// logKey should not have surrounding spaces.
func CostContextKey(logKey string) (string, bool) {
	ctxKey, ok := costContextKeys[logKey]
	return ctxKey, ok
}

// newFieldSet creates an O(1) lookup set from a slice of field names.
func newFieldSet(keys []string) map[string]struct{} {
	out := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		out[key] = struct{}{}
	}
	return out
}

// combineAccessLogContextFieldSpecs flattens multiple field-spec groups into a
// single slice preserving order. groups may be empty.
func combineAccessLogContextFieldSpecs(groups ...[]AccessLogContextFieldSpec) []AccessLogContextFieldSpec {
	total := 0
	for _, group := range groups {
		total += len(group)
	}
	out := make([]AccessLogContextFieldSpec, 0, total)
	for _, group := range groups {
		out = append(out, group...)
	}
	return out
}

// newContextKeySet builds a logKey → ctxKey reverse index from specs.
func newContextKeySet(specs []AccessLogContextFieldSpec) map[string]string {
	out := make(map[string]string, len(specs))
	for _, spec := range specs {
		out[spec.LogKey] = spec.CtxKey
	}
	return out
}

// newFixedAccessFieldSet builds a lookup set of "fixed" (non-trailing-token)
// log keys derived from specs. trailing must be non-nil.
func newFixedAccessFieldSet(specs []AccessLogContextFieldSpec, trailing map[string]struct{}) map[string]struct{} {
	out := make(map[string]struct{}, len(specs))
	for _, spec := range specs {
		if _, ok := trailing[spec.LogKey]; ok {
			continue
		}
		out[spec.LogKey] = struct{}{}
	}
	return out
}

// newAccessLogAllowedVarSet builds the full set of variable names that may
// appear in an access-log format string, combining fixed built-ins with the
// log keys from specs.
func newAccessLogAllowedVarSet(specs []AccessLogContextFieldSpec) map[string]struct{} {
	out := map[string]struct{}{
		"time_local": {},
		"status":     {},
		"latency":    {},
		"latency_ms": {},
		"client_ip":  {},
		"method":     {},
		"path":       {},
		"request_id": {},
		"appname":    {},
	}
	for _, spec := range specs {
		out[spec.LogKey] = struct{}{}
	}
	return out
}
