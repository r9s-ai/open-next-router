package dslconfig

import (
	"path/filepath"
	"testing"

	"github.com/r9s-ai/open-next-router/onr-core/pkg/dslmeta"
)

func TestStreamMetricsAggregator_OpenAIUsageLast_FinishFirst(t *testing.T) {
	meta := &dslmeta.Meta{API: "chat.completions", IsStream: true}
	usageCfg, finishCfg := mustLoadProviderMatchConfigs(t, "openai.conf", meta.API, meta.IsStream)
	agg := NewStreamMetricsAggregator(meta,
		usageCfg,
		finishCfg,
	)

	_ = agg.OnSSEDataJSON([]byte(`{"choices":[{"finish_reason":"stop"}]}`))
	_ = agg.OnSSEDataJSON([]byte(`{"choices":[{"finish_reason":"length"}]}`))
	_ = agg.OnSSEDataJSON([]byte(`{"usage":{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3,"prompt_tokens_details":{"cache_write_tokens":4}}}`))
	_ = agg.OnSSEDataJSON([]byte(`{"usage":{"prompt_tokens":9,"completion_tokens":8,"total_tokens":17,"prompt_tokens_details":{"cache_write_tokens":6}}}`))

	u, _, fr, ok := agg.Result()
	if !ok || u == nil {
		t.Fatalf("expected usage ok")
	}
	if u.TotalTokens != 17 {
		t.Fatalf("unexpected total tokens: %d", u.TotalTokens)
	}
	if u.InputTokenDetails == nil || u.InputTokenDetails.CacheWriteTokens != 6 {
		t.Fatalf("unexpected input token details: %+v", u.InputTokenDetails)
	}
	// finish_reason: first non-empty
	if fr != "stop" {
		t.Fatalf("unexpected finish_reason: %q", fr)
	}
}

func TestStreamMetricsAggregator_AnthropicSnapshot(t *testing.T) {
	meta := &dslmeta.Meta{API: "claude.messages", IsStream: true}
	usageCfg, finishCfg := mustLoadProviderMatchConfigs(t, "anthropic.conf", meta.API, meta.IsStream)
	agg := NewStreamMetricsAggregator(meta,
		usageCfg,
		finishCfg,
	)

	// message_start: usage under message.usage
	_ = agg.OnSSEEventDataJSON("message_start", []byte(`{"type":"message_start","message":{"usage":{"input_tokens":3,"output_tokens":0,"cache_creation":{"ephemeral_5m_input_tokens":5},"cache_creation_input_tokens":5}}}`))
	// message_delta: usage under top-level usage
	_ = agg.OnSSEEventDataJSON("message_delta", []byte(`{"type":"message_delta","usage":{"input_tokens":0,"output_tokens":7,"cache_read_input_tokens":2,"cache_creation_input_tokens":5}}`))
	// stop_reason appears in delta for anthropic
	_ = agg.OnSSEEventDataJSON("message_delta", []byte(`{"type":"message_delta","delta":{"stop_reason":"end_turn"}}`))

	u, cached, fr, ok := agg.Result()
	if !ok || u == nil {
		t.Fatalf("expected usage ok")
	}
	if u.InputTokens != 10 || u.OutputTokens != 7 || u.TotalTokens != 17 {
		t.Fatalf("unexpected usage: %+v", *u)
	}
	if cached != 2 {
		t.Fatalf("unexpected cached tokens: %d", cached)
	}
	if u.FlatFields == nil {
		t.Fatalf("expected FlatFields")
	}
	if got, want := u.FlatFields["cache_write_ttl_5m_tokens"], 5; got != want {
		t.Fatalf("cache_write_ttl_5m_tokens got %v, want %v", got, want)
	}
	if len(u.DebugFacts) == 0 {
		t.Fatalf("expected DebugFacts")
	}
	var foundCacheWrite bool
	for _, fact := range u.DebugFacts {
		if fact.Dimension == "cache_write" && fact.Quantity == 5 && fact.Attributes["ttl"] == "5m" {
			foundCacheWrite = true
			break
		}
	}
	if !foundCacheWrite {
		t.Fatalf("expected cache_write ttl debug fact, got %+v", u.DebugFacts)
	}
	if fr != "end_turn" {
		t.Fatalf("unexpected finish_reason: %q", fr)
	}
}

func TestStreamMetricsAggregator_AnthropicSnapshot_EmptyNestedUsageThenNonEmpty(t *testing.T) {
	meta := &dslmeta.Meta{API: "claude.messages", IsStream: true}
	usageCfg, finishCfg := mustLoadProviderMatchConfigs(t, "anthropic.conf", meta.API, meta.IsStream)
	agg := NewStreamMetricsAggregator(meta, usageCfg, finishCfg)

	if err := agg.OnSSEEventDataJSON("message_start", []byte(`{
	  "type":"message_start",
	  "message":{"usage":{"input_tokens":3,"cache_creation":{}}}
	}`)); err != nil {
		t.Fatalf("message_start: %v", err)
	}
	if err := agg.OnSSEEventDataJSON("message_delta", []byte(`{
	  "type":"message_delta",
	  "usage":{"output_tokens":7,"cache_creation":{"ephemeral_5m_input_tokens":5}}
	}`)); err != nil {
		t.Fatalf("message_delta: %v", err)
	}

	u, _, _, ok := agg.Result()
	if !ok || u == nil {
		t.Fatalf("expected usage ok, got usage=%+v ok=%v", u, ok)
	}
	if got, want := u.FlatFields["cache_write_ttl_5m_tokens"], 5; got != want {
		t.Fatalf("cache_write_ttl_5m_tokens got %v, want %v", got, want)
	}
}

func TestStreamMetricsAggregator_AnthropicSnapshot_DoesNotOverridePositiveWithZero(t *testing.T) {
	meta := &dslmeta.Meta{API: "claude.messages", IsStream: true}
	usageCfg, finishCfg := mustLoadProviderMatchConfigs(t, "anthropic.conf", meta.API, meta.IsStream)
	agg := NewStreamMetricsAggregator(meta,
		usageCfg,
		finishCfg,
	)

	_ = agg.OnSSEEventDataJSON("message_start", []byte(`{"type":"message_start","message":{"usage":{"input_tokens":12}}}`))
	_ = agg.OnSSEEventDataJSON("message_delta", []byte(`{"type":"message_delta","usage":{"cache_read_input_tokens":4,"cache_creation_input_tokens":9}}`))
	_ = agg.OnSSEEventDataJSON("message_delta", []byte(`{"type":"message_delta","usage":{"input_tokens":0,"output_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":0}}`))
	_ = agg.OnSSEEventDataJSON("message_delta", []byte(`{"type":"message_delta","usage":{"output_tokens":6}}`))

	u, cached, _, ok := agg.Result()
	if !ok || u == nil {
		t.Fatalf("expected usage ok")
	}
	if u.InputTokens != 25 || u.OutputTokens != 6 || u.TotalTokens != 31 {
		t.Fatalf("unexpected usage: %+v", *u)
	}
	if cached != 4 {
		t.Fatalf("unexpected cached tokens: %d", cached)
	}
	if u.InputTokenDetails == nil {
		t.Fatalf("expected InputTokenDetails")
	}
	if got, want := u.InputTokenDetails.CachedTokens, 4; got != want {
		t.Fatalf("CachedTokens got %d, want %d", got, want)
	}
	if got, want := u.InputTokenDetails.CacheWriteTokens, 9; got != want {
		t.Fatalf("CacheWriteTokens got %d, want %d", got, want)
	}
}

func TestStreamMetricsAggregator_AnthropicProviderSnapshot_WebSearchProjection(t *testing.T) {
	meta := &dslmeta.Meta{API: "claude.messages", IsStream: true}
	usageCfg, finishCfg := mustLoadProviderMatchConfigs(t, "anthropic.conf", meta.API, meta.IsStream)
	agg := NewStreamMetricsAggregator(meta, usageCfg, finishCfg)

	_ = agg.OnSSEEventDataJSON("message_start", []byte(`{"type":"message_start","message":{"usage":{"input_tokens":3,"cache_creation":{"ephemeral_5m_input_tokens":5},"cache_creation_input_tokens":5,"server_tool_use":{"web_search_requests":1}}}}`))
	_ = agg.OnSSEEventDataJSON("message_delta", []byte(`{"type":"message_delta","usage":{"output_tokens":7,"cache_read_input_tokens":2,"cache_creation_input_tokens":5}}`))

	u, cached, _, ok := agg.Result()
	if !ok || u == nil {
		t.Fatalf("expected usage ok")
	}
	if u.InputTokens != 10 || u.OutputTokens != 7 || u.TotalTokens != 17 {
		t.Fatalf("unexpected usage: %+v", *u)
	}
	if cached != 2 {
		t.Fatalf("unexpected cached tokens: %d", cached)
	}
	if u.FlatFields == nil {
		t.Fatalf("expected FlatFields")
	}
	if got, want := u.FlatFields["server_tool_web_search_calls"], 1; got != want {
		t.Fatalf("server_tool_web_search_calls=%v want=%v", got, want)
	}
	if got, want := u.FlatFields["cache_write_ttl_5m_tokens"], 5; got != want {
		t.Fatalf("cache_write_ttl_5m_tokens=%v want=%v", got, want)
	}
	found := false
	for _, fact := range u.DebugFacts {
		if fact.Dimension == "server_tool.web_search" && fact.Unit == "call" && fact.Quantity == 1 {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected server_tool.web_search call fact, got=%#v", u.DebugFacts)
	}
}

func TestStreamMetricsAggregator_GeminiUsage(t *testing.T) {
	meta := &dslmeta.Meta{API: "gemini.streamGenerateContent", IsStream: true}
	usageCfg, finishCfg := mustLoadProviderMatchConfigs(t, "gemini.conf", meta.API, meta.IsStream)
	agg := NewStreamMetricsAggregator(meta,
		usageCfg,
		finishCfg,
	)
	_ = agg.OnSSEDataJSON([]byte(`{"candidates":[{"finishReason":"STOP"}]}`))
	_ = agg.OnSSEDataJSON([]byte(`{"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":2,"thoughtsTokenCount":3,"totalTokenCount":6}}`))
	u, _, fr, ok := agg.Result()
	if !ok || u == nil {
		t.Fatalf("expected usage ok")
	}
	if u.InputTokens != 1 || u.OutputTokens != 5 || u.TotalTokens != 6 {
		t.Fatalf("unexpected usage: %+v", *u)
	}
	if fr != "STOP" {
		t.Fatalf("unexpected finish_reason: %q", fr)
	}
}

func TestStreamMetricsAggregator_GeminiUsageMultimodalBuiltin(t *testing.T) {
	meta := &dslmeta.Meta{API: "gemini.streamGenerateContent", IsStream: true}
	usageCfg, finishCfg := mustLoadProviderMatchConfigs(t, "gemini.conf", meta.API, meta.IsStream)
	agg := NewStreamMetricsAggregator(meta,
		usageCfg,
		finishCfg,
	)
	_ = agg.OnSSEDataJSON([]byte(`{"candidates":[{"finishReason":"STOP"}]}`))
	_ = agg.OnSSEDataJSON([]byte(`{
	  "usageMetadata":{
	    "promptTokenCount":81,
	    "candidatesTokenCount":40,
	    "thoughtsTokenCount":553,
	    "totalTokenCount":674,
	    "promptTokensDetails":[
	      {"modality":"TEXT","tokenCount":5},
	      {"modality":"IMAGE","tokenCount":12},
	      {"modality":"VIDEO","tokenCount":34},
	      {"modality":"AUDIO","tokenCount":76}
	    ]
	  }
	}`))
	u, _, fr, ok := agg.Result()
	if !ok || u == nil {
		t.Fatalf("expected usage ok")
	}
	if u.InputTokens != 81 || u.OutputTokens != 593 || u.TotalTokens != 674 {
		t.Fatalf("unexpected usage: %+v", *u)
	}
	if got, want := u.FlatFields["input_image_tokens"], 12; got != want {
		t.Fatalf("input_image_tokens=%v want=%v", got, want)
	}
	if got, want := u.FlatFields["input_video_tokens"], 34; got != want {
		t.Fatalf("input_video_tokens=%v want=%v", got, want)
	}
	if got, want := u.FlatFields["input_audio_tokens"], 76; got != want {
		t.Fatalf("input_audio_tokens=%v want=%v", got, want)
	}
	if fr != "STOP" {
		t.Fatalf("unexpected finish_reason: %q", fr)
	}
}

func TestStreamMetricsAggregator_GeminiSnakeCaseUsageIgnored(t *testing.T) {
	meta := &dslmeta.Meta{API: "gemini.streamGenerateContent", IsStream: true}
	usageCfg, finishCfg := mustLoadProviderMatchConfigs(t, "gemini.conf", meta.API, meta.IsStream)
	agg := NewStreamMetricsAggregator(meta,
		usageCfg,
		finishCfg,
	)
	_ = agg.OnSSEDataJSON([]byte(`{"usage_metadata":{"prompt_token_count":1,"candidates_token_count":2,"thoughts_token_count":3,"total_token_count":6}}`))
	u, _, _, ok := agg.Result()
	if ok || u != nil {
		t.Fatalf("did not expect snake_case gemini stream usage to be extracted: ok=%v usage=%#v", ok, u)
	}
}

func TestStreamMetricsAggregator_OpenAIResponsesStreamEnvelopeFinishReason(t *testing.T) {
	meta := &dslmeta.Meta{API: "responses", IsStream: true}
	usageCfg, finishCfg := mustLoadProviderMatchConfigs(t, "openai.conf", meta.API, meta.IsStream)
	agg := NewStreamMetricsAggregator(meta,
		usageCfg,
		finishCfg,
	)

	_ = agg.OnSSEDataJSON([]byte(`{"type":"response.created","response":{"status":"in_progress"}}`))
	_ = agg.OnSSEDataJSON([]byte(`{"type":"response.incomplete","response":{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"}}}`))

	_, _, fr, ok := agg.Result()
	if ok {
		t.Fatalf("did not expect usage ok for finish_reason-only events")
	}
	if fr != "max_output_tokens" {
		t.Fatalf("unexpected finish_reason: %q", fr)
	}
}

func TestStreamMetricsAggregator_OpenAIResponsesStreamUsageUsesSSEEventFilter(t *testing.T) {
	meta := &dslmeta.Meta{API: "responses", IsStream: true}
	usageCfg, finishCfg := mustLoadProviderMatchConfigs(t, "openai.conf", meta.API, meta.IsStream)
	agg := NewStreamMetricsAggregator(meta, usageCfg, finishCfg)

	_ = agg.OnSSEEventDataJSON("response.output_text.delta", []byte(`{"delta":"Hello"}`))
	_ = agg.OnSSEEventDataJSON("response.completed", []byte(`{
	  "type":"response.completed",
	  "response":{
	    "status":"completed",
	    "usage":{"input_tokens":11,"output_tokens":5,"input_tokens_details":{"cached_tokens":2,"cache_write_tokens":3}},
	    "output":[
	      {"type":"web_search_call","status":"completed"},
	      {"type":"web_search_call","status":"failed"}
	    ]
	  }
	}`))

	u, cached, _, ok := agg.Result()
	if !ok || u == nil {
		t.Fatalf("expected usage ok")
	}
	if u.InputTokens != 11 || u.OutputTokens != 5 || u.TotalTokens != 16 {
		t.Fatalf("unexpected usage: %+v", *u)
	}
	if cached != 2 {
		t.Fatalf("cached=%d want=2", cached)
	}
	if u.InputTokenDetails == nil || u.InputTokenDetails.CacheWriteTokens != 3 {
		t.Fatalf("unexpected input token details: %+v", u.InputTokenDetails)
	}
	if got, want := u.FlatFields["server_tool_web_search_calls"], 1; got != want {
		t.Fatalf("server_tool_web_search_calls=%v want=%v", got, want)
	}
}

func TestStreamMetricsAggregator_OpenAIResponsesStreamCacheWriteFinalEvents(t *testing.T) {
	for _, event := range []string{"response.completed", "response.incomplete"} {
		t.Run(event, func(t *testing.T) {
			meta := &dslmeta.Meta{API: "responses", IsStream: true}
			usageCfg, finishCfg := mustLoadProviderMatchConfigs(t, "openai.conf", meta.API, meta.IsStream)
			agg := NewStreamMetricsAggregator(meta, usageCfg, finishCfg)

			_ = agg.OnSSEEventDataJSON("response.output_text.delta", []byte(`{"delta":"Hello"}`))
			_ = agg.OnSSEEventDataJSON(event, []byte(`{
			  "response":{
			    "usage":{
			      "input_tokens":17,
			      "output_tokens":4,
			      "input_tokens_details":{"cached_tokens":5,"cache_write_tokens":7}
			    }
			  }
			}`))

			u, cached, _, ok := agg.Result()
			if !ok || u == nil || u.InputTokenDetails == nil {
				t.Fatalf("expected usage details, got ok=%v usage=%+v", ok, u)
			}
			if u.InputTokens != 17 || u.OutputTokens != 4 || u.TotalTokens != 21 {
				t.Fatalf("unexpected usage: %+v", *u)
			}
			if cached != 5 || u.InputTokenDetails.CachedTokens != 5 {
				t.Fatalf("cached=%d details=%+v want=5", cached, u.InputTokenDetails)
			}
			if u.InputTokenDetails.CacheWriteTokens != 7 {
				t.Fatalf("cache_write_tokens=%d want=7", u.InputTokenDetails.CacheWriteTokens)
			}
		})
	}
}

func TestStreamMetricsAggregator_UsageRootFactsRunAtResult(t *testing.T) {
	meta := &dslmeta.Meta{API: "responses", IsStream: true}
	usageCfg, finishCfg := mustLoadProviderMatchConfigs(t, "openai.conf", meta.API, meta.IsStream)
	agg := NewStreamMetricsAggregator(meta, usageCfg, finishCfg)

	_ = agg.OnSSEEventDataJSON("response.completed", []byte(`{
	  "type":"response.completed",
	  "response":{
	    "usage":{"input_tokens":11,"output_tokens":5},
	    "output":[{"type":"web_search_call","status":"completed"}]
	  }
	}`))

	if agg.lastUsage == nil {
		t.Fatalf("expected stream-time response fact usage before Result")
	}
	if got := agg.lastUsage.InputTokens; got != 0 {
		t.Fatalf("stream-time InputTokens got %d, want 0 before final usage_root extraction", got)
	}
	if got, want := agg.lastUsage.FlatFields["server_tool_web_search_calls"], 1; got != want {
		t.Fatalf("stream-time web search calls got %v, want %v", got, want)
	}

	u, _, _, ok := agg.Result()
	if !ok || u == nil {
		t.Fatalf("expected usage ok")
	}
	if got, want := u.InputTokens, 11; got != want {
		t.Fatalf("final InputTokens got %d, want %d", got, want)
	}
	if got, want := u.OutputTokens, 5; got != want {
		t.Fatalf("final OutputTokens got %d, want %d", got, want)
	}
}

func TestStreamMetricsAggregator_UsageRootFinalDebugFactsMergeAdditiveOutputPaths(t *testing.T) {
	meta := &dslmeta.Meta{API: "chat.completions", IsStream: true}
	usageCfg := &UsageExtractConfig{
		Mode: usageModeCustom,
		usageRoots: []usageRootConfig{
			{Path: "$.usage"},
		},
		facts: []usageFactConfig{
			{Dimension: "input", Unit: "token", Path: "$.prompt_tokens"},
			{Dimension: "output", Unit: "token", Path: "$.completion_tokens"},
			{Dimension: "output", Unit: "token", Path: "$.completion_tokens_details.reasoning_tokens"},
			{Dimension: "server_tool.web_search", Unit: "call", Source: "response", CountPath: "$.choices[*].delta.annotations"},
		},
	}
	agg := NewStreamMetricsAggregator(meta, usageCfg, nil)

	_ = agg.OnSSEDataJSON([]byte(`{"choices":[{"delta":{"annotations":[{"type":"web_search_call"}]}}]}`))
	_ = agg.OnSSEDataJSON([]byte(`{
	  "choices":[],
	  "usage":{
	    "prompt_tokens":4,
	    "completion_tokens":1,
	    "total_tokens":27,
	    "completion_tokens_details":{"reasoning_tokens":22}
	  }
	}`))

	u, _, _, ok := agg.Result()
	if !ok || u == nil {
		t.Fatalf("expected usage ok")
	}
	if u.InputTokens != 4 || u.OutputTokens != 23 || u.TotalTokens != 27 {
		t.Fatalf("unexpected usage: %+v", *u)
	}
	if got, want := u.FlatFields["server_tool_web_search_calls"], 1; got != want {
		t.Fatalf("server_tool_web_search_calls=%v want=%v", got, want)
	}

	outputFactCount := 0
	outputFactTotal := 0.0
	for _, fact := range u.DebugFacts {
		if fact.Dimension == "output" && fact.Unit == "token" {
			outputFactCount++
			outputFactTotal += fact.Quantity
		}
	}
	if outputFactCount != 1 || outputFactTotal != 23 {
		t.Fatalf("output debug facts count=%d total=%v want count=1 total=23; facts=%#v", outputFactCount, outputFactTotal, u.DebugFacts)
	}
}

func TestStreamMetricsAggregator_UsageRootExcludeField(t *testing.T) {
	meta := &dslmeta.Meta{API: "claude.messages", IsStream: true}
	usageCfg := &UsageExtractConfig{
		Mode: usageModeCustom,
		usageRoots: []usageRootConfig{
			{Path: "$.message.usage", Event: "message_start", EventOptional: true, ExcludeFields: []string{"output_tokens"}},
			{Path: "$.usage", Event: "message_delta", EventOptional: true},
		},
		facts: []usageFactConfig{
			{Dimension: "input", Unit: "token", Path: "$.input_tokens"},
			{Dimension: "output", Unit: "token", Path: "$.output_tokens"},
			{Dimension: "cache_read", Unit: "token", Path: "$.cache_read_input_tokens"},
			{Dimension: "cache_write", Unit: "token", Path: "$.cache_creation_1h_input_tokens", Attrs: map[string]string{"ttl": "1h"}},
			{Dimension: "cache_write", Unit: "token", Path: "$.cache_creation_5m_input_tokens", Attrs: map[string]string{"ttl": "5m"}},
		},
	}
	agg := NewStreamMetricsAggregator(meta, usageCfg, nil)

	_ = agg.OnSSEEventDataJSON("message_start", []byte(`{
	  "type":"message_start",
	  "message":{
	    "id":"msg_c",
	    "model":"claude-sonnet-4-6",
	    "usage":{
	      "input_tokens":50,
	      "output_tokens":1,
	      "cache_read_input_tokens":3,
	      "cache_creation_1h_input_tokens":10000,
	      "cache_creation_5m_input_tokens":30000
	    }
	  }
	}`))
	_ = agg.OnSSEEventDataJSON("message_delta", []byte(`{
	  "type":"message_delta",
	  "usage":{"output_tokens":7}
	}`))

	u, cached, _, ok := agg.Result()
	if !ok || u == nil {
		t.Fatalf("expected usage ok")
	}
	if got, want := u.InputTokens, 50; got != want {
		t.Fatalf("InputTokens got %d, want %d", got, want)
	}
	if got, want := u.OutputTokens, 7; got != want {
		t.Fatalf("OutputTokens got %d, want %d", got, want)
	}
	if got, want := cached, 3; got != want {
		t.Fatalf("cached got %d, want %d", got, want)
	}
	if u.InputTokenDetails == nil {
		t.Fatalf("expected input token details")
	}
	if got, want := u.InputTokenDetails.CachedTokens, 3; got != want {
		t.Fatalf("CachedTokens got %d, want %d", got, want)
	}
	if got, want := u.InputTokenDetails.CacheWriteTokens, 40000; got != want {
		t.Fatalf("CacheWriteTokens got %d, want %d", got, want)
	}
	if got, want := u.FlatFields["cache_write_ttl_1h_tokens"], 10000; got != want {
		t.Fatalf("cache_write_ttl_1h_tokens got %v, want %v", got, want)
	}
	if got, want := u.FlatFields["cache_write_ttl_5m_tokens"], 30000; got != want {
		t.Fatalf("cache_write_ttl_5m_tokens got %v, want %v", got, want)
	}
}

func TestStreamMetricsAggregator_FinishReasonUsesSSEEventFilter(t *testing.T) {
	meta := &dslmeta.Meta{API: "responses", IsStream: true}
	finishCfg := FinishReasonExtractConfig{Mode: usageModeCustom}
	finishCfg.addFinishReasonPathRule("$.response.incomplete_details.reason", false, "response.incomplete", true)
	finishCfg.addFinishReasonPathRule("$.response.status", true, "response.completed", true)
	agg := NewStreamMetricsAggregator(meta, &UsageExtractConfig{}, &finishCfg)

	_ = agg.OnSSEEventDataJSON("response.output_text.delta", []byte(`{"response":{"status":"completed","incomplete_details":{"reason":"max_output_tokens"}}}`))
	_ = agg.OnSSEEventDataJSON("response.completed", []byte(`{"response":{"status":"completed"}}`))

	_, _, fr, ok := agg.Result()
	if ok {
		t.Fatalf("did not expect usage ok for finish_reason-only events")
	}
	if fr != "completed" {
		t.Fatalf("unexpected finish_reason: %q", fr)
	}
}

func TestStreamMetricsAggregator_OpenAIResponsesStreamUsageFallsBackWithoutEvent(t *testing.T) {
	meta := &dslmeta.Meta{API: "responses", IsStream: true}
	usageCfg := UsageExtractConfig{
		Mode: usageModeCustom,
		facts: []usageFactConfig{
			{Dimension: "input", Unit: "token", Path: "$.response.usage.input_tokens", Event: "response.completed", EventOptional: true},
			{Dimension: "output", Unit: "token", Path: "$.response.usage.output_tokens", Event: "response.completed", EventOptional: true},
			{Dimension: "cache_read", Unit: "token", Path: "$.response.usage.input_tokens_details.cached_tokens", Event: "response.completed", EventOptional: true},
			{Dimension: "server_tool.web_search", Unit: "call", CountPath: "$.response.output[*]", Type: "web_search_call", Status: "completed", Event: "response.completed", EventOptional: true},
		},
	}
	finishCfg := FinishReasonExtractConfig{Mode: usageModeCustom}
	agg := NewStreamMetricsAggregator(meta, &usageCfg, &finishCfg)

	_ = agg.OnSSEDataJSON([]byte(`{
	  "response":{
	    "status":"completed",
	    "usage":{"input_tokens":11,"output_tokens":5,"input_tokens_details":{"cached_tokens":2}},
	    "output":[{"type":"web_search_call","status":"completed"}]
	  }
	}`))

	u, cached, _, ok := agg.Result()
	if !ok || u == nil {
		t.Fatalf("expected usage ok")
	}
	if u.InputTokens != 11 || u.OutputTokens != 5 || u.TotalTokens != 16 {
		t.Fatalf("unexpected usage: %+v", *u)
	}
	if cached != 2 {
		t.Fatalf("cached=%d want=2", cached)
	}
	if got, want := u.FlatFields["server_tool_web_search_calls"], 1; got != want {
		t.Fatalf("server_tool_web_search_calls=%v want=%v", got, want)
	}
}

func TestStreamMetricsAggregator_OpenAIResponsesProviderFallbackWithoutEvent_DoesNotDoubleCount(t *testing.T) {
	meta := &dslmeta.Meta{API: "responses", IsStream: true}
	usageCfg, finishCfg := mustLoadProviderMatchConfigs(t, "openai.conf", meta.API, meta.IsStream)
	agg := NewStreamMetricsAggregator(meta, usageCfg, finishCfg)

	_ = agg.OnSSEDataJSON([]byte(`{
	  "response":{
	    "status":"completed",
	    "usage":{"input_tokens":11,"output_tokens":5,"input_tokens_details":{"cached_tokens":2}},
	    "output":[{"type":"web_search_call","status":"completed"}]
	  }
	}`))

	u, cached, _, ok := agg.Result()
	if !ok || u == nil {
		t.Fatalf("expected usage ok")
	}
	if u.InputTokens != 11 || u.OutputTokens != 5 || u.TotalTokens != 16 {
		t.Fatalf("unexpected usage: %+v", *u)
	}
	if cached != 2 {
		t.Fatalf("cached=%d want=2", cached)
	}
	if got, want := u.FlatFields["server_tool_web_search_calls"], 1; got != want {
		t.Fatalf("server_tool_web_search_calls=%v want=%v", got, want)
	}
}

func TestStreamMetricsAggregator_AnthropicInputIncludesCacheReturnsTotalInput(t *testing.T) {
	meta := &dslmeta.Meta{API: "claude.messages", IsStream: true}
	usageCfg := UsageExtractConfig{
		Mode: usageModeCustom,
		facts: []usageFactConfig{
			{Dimension: "input", Unit: "token", Path: "$.message.usage.input_tokens", Event: "message_start", EventOptional: true},
			{Dimension: "input", Unit: "token", Path: "$.usage.cache_creation_input_tokens", Event: "message_delta", EventOptional: true},
			{Dimension: "output", Unit: "token", Path: "$.usage.output_tokens", Event: "message_delta", EventOptional: true},
			{Dimension: "cache_write", Unit: "token", Path: "$.usage.cache_creation_input_tokens", Event: "message_delta", EventOptional: true},
		},
	}
	agg := NewStreamMetricsAggregator(meta, &usageCfg, &FinishReasonExtractConfig{Mode: usageModeCustom})

	_ = agg.OnSSEEventDataJSON("message_start", []byte(`{"type":"message_start","message":{"usage":{"input_tokens":21}}}`))
	_ = agg.OnSSEEventDataJSON("message_delta", []byte(`{"type":"message_delta","usage":{"cache_creation_input_tokens":140,"output_tokens":9}}`))

	u, _, _, ok := agg.Result()
	if !ok || u == nil {
		t.Fatalf("expected usage ok")
	}
	if u.InputTokens != 161 || u.PromptTokens != 161 || u.OutputTokens != 9 || u.TotalTokens != 170 {
		t.Fatalf("unexpected usage: %+v", *u)
	}
	if u.InputTokenDetails == nil || u.InputTokenDetails.CacheWriteTokens != 140 {
		t.Fatalf("unexpected input token details: %+v", u.InputTokenDetails)
	}
}

func TestStreamMetricsAggregator_AnthropicCacheOnlyInputReturnsCacheInput(t *testing.T) {
	meta := &dslmeta.Meta{API: "claude.messages", IsStream: true}
	usageCfg, finishCfg := mustLoadProviderMatchConfigs(t, "anthropic.conf", meta.API, meta.IsStream)
	agg := NewStreamMetricsAggregator(meta, usageCfg, finishCfg)
	if !agg.inputIncludesCache {
		t.Fatalf("expected inputIncludesCache")
	}

	_ = agg.OnSSEEventDataJSON("message_delta", []byte(`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"cache_creation_input_tokens":140,"output_tokens":10}}`))

	u, _, _, ok := agg.Result()
	if !ok || u == nil {
		t.Fatalf("expected usage ok")
	}
	if u.InputTokens != 140 || u.PromptTokens != 140 || u.OutputTokens != 10 || u.TotalTokens != 150 {
		t.Fatalf("unexpected usage: %+v", *u)
	}
	if u.InputTokenDetails == nil || u.InputTokenDetails.CacheWriteTokens != 140 {
		t.Fatalf("unexpected input token details: %+v", u.InputTokenDetails)
	}
}

func TestStreamMetricsAggregator_AnthropicStreamUsageFallsBackWithoutEvent(t *testing.T) {
	meta := &dslmeta.Meta{API: "claude.messages", IsStream: true}
	usageCfg := UsageExtractConfig{
		Mode: usageModeCustom,
		facts: []usageFactConfig{
			{Dimension: "input", Unit: "token", Path: "$.message.usage.input_tokens", Event: "message_start", EventOptional: true},
			{Dimension: "input", Unit: "token", Path: "$.message.usage.cache_read_input_tokens", Event: "message_start", EventOptional: true},
			{Dimension: "input", Unit: "token", Path: "$.message.usage.cache_creation_input_tokens", Event: "message_start", EventOptional: true},
			{Dimension: "output", Unit: "token", Path: "$.usage.output_tokens", Event: "message_delta", EventOptional: true},
			{Dimension: "cache_read", Unit: "token", Path: "$.message.usage.cache_read_input_tokens", Event: "message_start", EventOptional: true},
			{Dimension: "server_tool.web_search", Unit: "call", Path: "$.message.usage.server_tool_use.web_search_requests", Event: "message_start", EventOptional: true},
			{Dimension: "cache_write", Unit: "token", Path: "$.message.usage.cache_creation_input_tokens", Event: "message_start", EventOptional: true},
		},
	}
	finishCfg := FinishReasonExtractConfig{Mode: usageModeCustom}
	agg := NewStreamMetricsAggregator(meta, &usageCfg, &finishCfg)

	_ = agg.OnSSEDataJSON([]byte(`{"message":{"usage":{"input_tokens":8,"cache_read_input_tokens":2,"cache_creation_input_tokens":3,"server_tool_use":{"web_search_requests":1}}},"usage":{"output_tokens":5}}`))

	u, cached, _, ok := agg.Result()
	if !ok || u == nil {
		t.Fatalf("expected usage ok")
	}
	if u.InputTokens != 13 || u.OutputTokens != 5 || u.TotalTokens != 18 {
		t.Fatalf("unexpected usage: %+v", *u)
	}
	if cached != 2 {
		t.Fatalf("cached=%d want=2", cached)
	}
	if got, want := u.FlatFields["server_tool_web_search_calls"], 1; got != want {
		t.Fatalf("server_tool_web_search_calls=%v want=%v", got, want)
	}
}

func TestStreamMetricsAggregator_CustomMerge_DoesNotOverrideWithZero(t *testing.T) {
	meta := &dslmeta.Meta{API: "claude.messages", IsStream: true}

	inExpr, err := ParseUsageExpr("$.usage.input_tokens + $.message.usage.input_tokens")
	if err != nil {
		t.Fatalf("ParseUsageExpr input: %v", err)
	}
	outExpr, err := ParseUsageExpr("$.usage.output_tokens + $.message.usage.output_tokens")
	if err != nil {
		t.Fatalf("ParseUsageExpr output: %v", err)
	}

	agg := NewStreamMetricsAggregator(meta,
		&UsageExtractConfig{
			Mode:             "custom",
			InputTokensExpr:  inExpr,
			OutputTokensExpr: outExpr,
		},
		func() *FinishReasonExtractConfig {
			_, cfg := mustLoadProviderMatchConfigs(t, "anthropic.conf", meta.API, meta.IsStream)
			return cfg
		}(),
	)

	// event 1: input tokens appear under message.usage
	_ = agg.OnSSEDataJSON([]byte(`{"type":"message_start","message":{"usage":{"input_tokens":9,"output_tokens":1}}}`))
	// event 2: output tokens appear under usage, but input is missing (zero) in this event
	_ = agg.OnSSEDataJSON([]byte(`{"type":"message_delta","usage":{"output_tokens":18}}`))

	u, _, _, ok := agg.Result()
	if !ok || u == nil {
		t.Fatalf("expected usage ok")
	}
	if u.InputTokens != 9 || u.OutputTokens != 18 || u.TotalTokens != 27 {
		t.Fatalf("unexpected usage: %+v", *u)
	}
}

func TestStreamMetricsAggregator_CustomUsageFactMerge_CacheFirstOutputLater(t *testing.T) {
	meta := &dslmeta.Meta{API: "claude.messages", IsStream: true}
	agg := NewStreamMetricsAggregator(meta,
		&UsageExtractConfig{
			Mode: "custom",
			facts: []usageFactConfig{
				{Dimension: "input", Unit: "token", Path: "$.usage.input_tokens"},
				{Dimension: "output", Unit: "token", Path: "$.usage.output_tokens"},
				{Dimension: "cache_read", Unit: "token", Path: "$.usage.cache_read_input_tokens"},
				{Dimension: "cache_write", Unit: "token", Path: "$.usage.cache_creation.ephemeral_5m_input_tokens", Attrs: map[string]string{"ttl": "5m"}},
				{Dimension: "cache_write", Unit: "token", Path: "$.usage.cache_creation.ephemeral_1h_input_tokens", Attrs: map[string]string{"ttl": "1h"}},
				{Dimension: "cache_write", Unit: "token", Path: "$.usage.cache_creation_input_tokens", Fallback: true},
			},
		},
		func() *FinishReasonExtractConfig {
			_, cfg := mustLoadProviderMatchConfigs(t, "anthropic.conf", meta.API, meta.IsStream)
			return cfg
		}(),
	)

	_ = agg.OnSSEDataJSON([]byte(`{"type":"message_start","usage":{"input_tokens":11,"cache_read_input_tokens":3,"cache_creation":{"ephemeral_5m_input_tokens":7,"ephemeral_1h_input_tokens":0},"cache_creation_input_tokens":7}}`))
	_ = agg.OnSSEDataJSON([]byte(`{"type":"message_delta","usage":{"output_tokens":5}}`))

	u, cached, _, ok := agg.Result()
	if !ok || u == nil {
		t.Fatalf("expected usage ok")
	}
	if u.InputTokens != 11 || u.OutputTokens != 5 || u.TotalTokens != 16 {
		t.Fatalf("unexpected usage: %+v", *u)
	}
	if cached != 3 {
		t.Fatalf("unexpected cached tokens: %d", cached)
	}
	if u.InputTokenDetails == nil {
		t.Fatalf("expected InputTokenDetails")
	}
	if got, want := u.InputTokenDetails.CacheWriteTokens, 7; got != want {
		t.Fatalf("CacheWriteTokens got %d, want %d", got, want)
	}
	if u.FlatFields == nil {
		t.Fatalf("expected FlatFields")
	}
	if got, want := u.FlatFields["cache_write_ttl_5m_tokens"], 7; got != want {
		t.Fatalf("cache_write_ttl_5m_tokens got %v, want %v", got, want)
	}
	if got, want := u.FlatFields["cache_write_ttl_1h_tokens"], 0; got != want {
		t.Fatalf("cache_write_ttl_1h_tokens got %v, want %v", got, want)
	}
}

func TestStreamMetricsAggregator_OpenAIChatCompletionsMultimodalRealStream(t *testing.T) {
	meta := &dslmeta.Meta{API: "chat.completions", IsStream: true}
	usageCfg, finishCfg := mustLoadProviderMatchConfigs(t, "openai.conf", meta.API, meta.IsStream)
	agg := NewStreamMetricsAggregator(meta, usageCfg, finishCfg)

	agg.OnSSETail(mustReadSharedTestData(t, filepath.Join("openai", "chat_completions_multimodal_real.sse")))

	u, cached, fr, ok := agg.Result()
	if !ok || u == nil {
		t.Fatalf("expected usage ok")
	}
	if u.InputTokens != 36852 || u.OutputTokens != 1 || u.TotalTokens != 36853 {
		t.Fatalf("unexpected usage: %+v", *u)
	}
	if cached != 0 {
		t.Fatalf("cached=%d want=0", cached)
	}
	if fr != "stop" {
		t.Fatalf("unexpected finish_reason: %q", fr)
	}
}

func TestStreamMetricsAggregator_UnrecognizedTypePreservesEventOptional(t *testing.T) {
	// SSE stream that emits data-only frames (no "event:" lines). The JSON payload
	// contains a generic "type":"response" label — not a known event name in the
	// configured rules. Before the fix, this type was promoted to the event name,
	// which caused event_optional=true rules to skip the payload, dropping the
	// 10 input tokens and the finish_reason.
	meta := &dslmeta.Meta{API: "responses", IsStream: true}
	usageCfg := UsageExtractConfig{
		Mode: usageModeCustom,
		facts: []usageFactConfig{
			{Dimension: "input", Unit: "token", Source: "response", Path: "$.response.usage.input_tokens", Event: "response.completed", EventOptional: true},
		},
	}
	finishCfg := FinishReasonExtractConfig{Mode: "custom"}
	finishCfg.addFinishReasonPathRule("$.response.status", false, "response.completed", true)

	agg := NewStreamMetricsAggregator(meta, &usageCfg, &finishCfg)

	// data-only frame with generic type="response" (not a recognized event name)
	payload := []byte(`{"type":"response","response":{"status":"completed","usage":{"input_tokens":10}}}`)
	if err := agg.OnSSEEventDataJSON("", payload); err != nil {
		t.Fatalf("OnSSEEventDataJSON: %v", err)
	}

	u, _, fr, ok := agg.Result()
	if !ok || u == nil {
		t.Fatalf("expected usage ok, got usage=%v ok=%v", u, ok)
	}
	if u.InputTokens != 10 {
		t.Fatalf("InputTokens got %d, want 10", u.InputTokens)
	}
	if fr != "completed" {
		t.Fatalf("finish_reason got %q, want %q", fr, "completed")
	}
}

func TestStreamMetricsAggregator_RecognizedTypeIsPromotedToEvent(t *testing.T) {
	// A data-only SSE frame whose "type" field exactly matches a configured event name
	// must still be promoted so event-scoped rules fire correctly (non-regression).
	meta := &dslmeta.Meta{API: "responses", IsStream: true}
	usageCfg := UsageExtractConfig{
		Mode: usageModeCustom,
		facts: []usageFactConfig{
			{Dimension: "input", Unit: "token", Source: "response", Path: "$.response.usage.input_tokens", Event: "response.completed", EventOptional: true},
		},
	}
	finishCfg := FinishReasonExtractConfig{Mode: "custom"}
	finishCfg.addFinishReasonPathRule("$.response.status", false, "response.completed", true)

	agg := NewStreamMetricsAggregator(meta, &usageCfg, &finishCfg)

	payload := []byte(`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":10}}}`)
	if err := agg.OnSSEEventDataJSON("", payload); err != nil {
		t.Fatalf("OnSSEEventDataJSON: %v", err)
	}

	u, _, fr, ok := agg.Result()
	if !ok || u == nil {
		t.Fatalf("expected usage ok, got usage=%v ok=%v", u, ok)
	}
	if u.InputTokens != 10 {
		t.Fatalf("InputTokens got %d, want 10", u.InputTokens)
	}
	if fr != "completed" {
		t.Fatalf("finish_reason got %q, want %q", fr, "completed")
	}
}

func TestStreamMetricsAggregator_ConfiguredEventNamePromotedWithoutDot(t *testing.T) {
	// A data-only SSE stream (no "event:" lines) using Anthropic-style protocol where
	// frames carry a plain "type" label without a dot (e.g. "message_delta"). The
	// configured fact and finish_reason path both require event="message_delta" without
	// event_optional. Before the fix, the type was not promoted (no dot), so both rules
	// were skipped — dropping the 10 output tokens and the end_turn reason.
	meta := &dslmeta.Meta{API: "messages", IsStream: true}
	usageCfg := UsageExtractConfig{
		Mode: usageModeCustom,
		facts: []usageFactConfig{
			{Dimension: "output", Unit: "token", Source: "response", Path: "$.usage.output_tokens", Event: "message_delta"},
		},
	}
	finishCfg := FinishReasonExtractConfig{Mode: "custom"}
	finishCfg.addFinishReasonPathRule("$.delta.stop_reason", false, "message_delta", false)

	agg := NewStreamMetricsAggregator(meta, &usageCfg, &finishCfg)

	payload := []byte(`{"type":"message_delta","usage":{"output_tokens":10},"delta":{"stop_reason":"end_turn"}}`)
	if err := agg.OnSSEEventDataJSON("", payload); err != nil {
		t.Fatalf("OnSSEEventDataJSON: %v", err)
	}

	u, _, fr, ok := agg.Result()
	if !ok || u == nil {
		t.Fatalf("expected usage ok, got usage=%v ok=%v", u, ok)
	}
	if u.OutputTokens != 10 {
		t.Fatalf("OutputTokens got %d, want 10", u.OutputTokens)
	}
	if fr != "end_turn" {
		t.Fatalf("finish_reason got %q, want %q", fr, "end_turn")
	}
}

func TestStreamMetricsAggregator_PipeSeparatedConfiguredEventNamePromoted(t *testing.T) {
	// A data-only SSE frame whose "type" is "message_delta". The fact's event field
	// is a pipe-separated list "message_delta|message_stop". Before the fix,
	// hasConfiguredEventName compared the whole string with EqualFold and never
	// matched, so the type was not promoted and the 10 output tokens were dropped.
	meta := &dslmeta.Meta{API: "messages", IsStream: true}
	usageCfg := UsageExtractConfig{
		Mode: usageModeCustom,
		facts: []usageFactConfig{
			{Dimension: "output", Unit: "token", Source: "response", Path: "$.usage.output_tokens", Event: "message_delta|message_stop"},
		},
	}
	agg := NewStreamMetricsAggregator(meta, &usageCfg, nil)

	payload := []byte(`{"type":"message_delta","usage":{"output_tokens":10}}`)
	if err := agg.OnSSEEventDataJSON("", payload); err != nil {
		t.Fatalf("OnSSEEventDataJSON: %v", err)
	}

	u, _, _, ok := agg.Result()
	if !ok || u == nil {
		t.Fatalf("expected usage ok, got usage=%v ok=%v", u, ok)
	}
	if u.OutputTokens != 10 {
		t.Fatalf("OutputTokens got %d, want 10", u.OutputTokens)
	}
}

func TestStreamMetricsAggregator_EmptyEventRootDoesNotPromoteGenericType(t *testing.T) {
	// A data-only SSE frame with type:"response" (generic, no dot). The usageCfg has
	// an empty-event fact (fires for any event). Before the fix, hasConfiguredEventName
	// called matchesUsageEvent(candidate, "", false) which returns true for any candidate,
	// so "response" was incorrectly promoted to an event name. The finish_reason rules
	// all required event="response.completed" or event="response.incomplete", so none
	// matched the promoted event="response" and the finish_reason was silently dropped.
	// Usage was still extracted because the empty-event fact fires for any event.
	meta := &dslmeta.Meta{API: "responses", IsStream: false}
	usageCfg := UsageExtractConfig{
		Mode: usageModeCustom,
		facts: []usageFactConfig{
			// no Event field — fires for any event
			{Dimension: "input", Unit: "token", Source: "response", Path: "$.usage.input_tokens"},
		},
	}
	finishCfg := FinishReasonExtractConfig{Mode: "custom"}
	finishCfg.addFinishReasonPathRule("$.status", false, "response.completed", true)

	agg := NewStreamMetricsAggregator(meta, &usageCfg, &finishCfg)

	payload := []byte(`{"type":"response","status":"completed","usage":{"input_tokens":10}}`)
	if err := agg.OnSSEEventDataJSON("", payload); err != nil {
		t.Fatalf("OnSSEEventDataJSON: %v", err)
	}

	u, _, fr, ok := agg.Result()
	if !ok || u == nil {
		t.Fatalf("expected usage ok, got usage=%v ok=%v", u, ok)
	}
	if u.InputTokens != 10 {
		t.Fatalf("InputTokens got %d, want 10", u.InputTokens)
	}
	if fr != "completed" {
		t.Fatalf("finish_reason got %q, want %q (empty-event fact must not promote generic type)", fr, "completed")
	}
}
