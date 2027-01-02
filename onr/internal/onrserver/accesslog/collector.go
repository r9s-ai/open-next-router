package accesslog

import (
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/r9s-ai/open-next-router/onr-core/pkg/appnameinfer"
	"github.com/r9s-ai/open-next-router/onr/internal/logx"
)

var accessLogFieldSpecs = logx.AccessLogContextFieldSpecs()

type Collector struct {
	requestIDHeaderKey string
	appNameInfer       struct {
		enabled bool
		unknown string
	}
}

// NewCollector returns a non-nil access log collector.
// requestIDHeaderKey is the Gin context key used to look up the request ID; raw value accepted.
// appNameInferUnknown is TrimSpace'd internally; it is used as the fallback appname when inference yields no match.
func NewCollector(requestIDHeaderKey string, appNameInferEnabled bool, appNameInferUnknown string) *Collector {
	c := &Collector{requestIDHeaderKey: requestIDHeaderKey}
	c.appNameInfer.enabled = appNameInferEnabled
	c.appNameInfer.unknown = strings.TrimSpace(appNameInferUnknown)
	return c
}

// Collect requires a non-nil Gin context from the request logging middleware path.
func (c *Collector) Collect(ctx *gin.Context, latency time.Duration) map[string]any {
	out := make(map[string]any, len(accessLogFieldSpecs)+3)
	if v := strings.TrimSpace(ctx.GetString(c.requestIDHeaderKey)); v != "" {
		out["request_id"] = v
	}
	if v := c.resolveAppNameForLog(ctx); v != "" {
		out["appname"] = v
	}
	out["latency_ms"] = latency.Milliseconds()
	if v, ok := ctx.Get("onr.latency_ms"); ok {
		switch n := v.(type) {
		case int64:
			out["latency_ms"] = n
		case int:
			out["latency_ms"] = int64(n)
		default:
			out["latency_ms"] = v
		}
	}
	copyContextFieldsBySpec(ctx, out, accessLogFieldSpecs)
	copyUsageExtraFields(ctx, out)
	return out
}

// copyContextFieldsBySpec copies fields from the Gin context into dst using the provided field specs.
// ctx must be non-nil. dst must be non-nil. specs may be empty.
func copyContextFieldsBySpec(ctx *gin.Context, dst map[string]any, specs []logx.AccessLogContextFieldSpec) {
	for _, s := range specs {
		if v, ok := ctx.Get(s.CtxKey); ok {
			dst[s.LogKey] = v
		}
	}
}

// copyUsageExtraFields requires a non-nil Gin context from Collect.
func copyUsageExtraFields(ctx *gin.Context, dst map[string]any) {
	switch keys := any(ctx.Keys).(type) {
	case map[string]any:
		for key, value := range keys {
			copyUsageExtraField(dst, key, value)
		}
	case map[any]any:
		copyUsageExtraFieldsFromAnyKeyedMap(dst, keys)
	}
}

// copyUsageExtraFieldsFromAnyKeyedMap iterates over keys (a Gin context map with any-typed keys)
// and copies entries that satisfy copyUsageExtraField. dst must be non-nil.
func copyUsageExtraFieldsFromAnyKeyedMap(dst map[string]any, keys map[any]any) {
	for key, value := range keys {
		key, ok := key.(string)
		if !ok {
			continue
		}
		copyUsageExtraField(dst, key, value)
	}
}

// copyUsageExtraField copies a single Gin context entry into dst if key has the
// "onr.usage_extra." prefix and the remainder is non-blank.
// dst must be non-nil. key and value are used verbatim.
func copyUsageExtraField(dst map[string]any, key string, value any) {
	if !strings.HasPrefix(key, "onr.usage_extra.") {
		return
	}
	logKey := strings.TrimPrefix(key, "onr.usage_extra.")
	if strings.TrimSpace(logKey) == "" {
		return
	}
	dst[logKey] = value
}

// resolveAppNameForLog requires a non-nil Gin context from Collect.
func (c *Collector) resolveAppNameForLog(ctx *gin.Context) string {
	if v := strings.TrimSpace(ctx.GetHeader("appname")); v != "" {
		return v
	}
	if !c.appNameInfer.enabled {
		return ""
	}
	if v, ok := appnameinfer.Infer(ctx.GetHeader("User-Agent")); ok {
		return v
	}
	return c.appNameInfer.unknown
}
