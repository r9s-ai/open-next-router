package apitransform

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMapGeminiGenerateContentToOpenAIChatCompletions_Basic(t *testing.T) {
	in := []byte(`{
  "system_instruction":{"parts":[{"text":"sys"}]},
  "contents":[{"role":"user","parts":[{"text":"hi"}]}],
  "generation_config":{"temperature":0.2,"topP":0.9,"maxOutputTokens":128,"candidateCount":1}
}`)
	var obj map[string]any
	if err := json.Unmarshal(in, &obj); err != nil {
		t.Fatalf("unexpected unmarshal error: %v", err)
	}
	outObj, err := MapGeminiGenerateContentToOpenAIChatCompletionsObject(obj)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, err := json.Marshal(outObj)
	if err != nil {
		t.Fatalf("unexpected marshal error: %v", err)
	}
	s := string(out)
	if !containsAll(s, `"role":"system"`, `"content":"sys"`, `"role":"user"`, `"content":"hi"`, `"max_tokens":128`) {
		t.Fatalf("unexpected mapped output: %s", s)
	}
}

func TestMapGeminiGenerateContentToOpenAIChatCompletions_ModelAndStream(t *testing.T) {
	in := []byte(`{
  "model":"gpt-4o-mini",
  "stream":true,
  "stream_options":{"include_usage":true},
  "contents":[{"role":"user","parts":[{"text":"hi"}]}],
  "generationConfig":{"maxOutputTokens":32}
}`)
	var obj map[string]any
	if err := json.Unmarshal(in, &obj); err != nil {
		t.Fatalf("unexpected unmarshal error: %v", err)
	}
	outObj, err := MapGeminiGenerateContentToOpenAIChatCompletionsObject(obj)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, err := json.Marshal(outObj)
	if err != nil {
		t.Fatalf("unexpected marshal error: %v", err)
	}
	s := string(out)
	if !containsAll(s, `"model":"gpt-4o-mini"`, `"stream":true`, `"include_usage":true`, `"max_tokens":32`) {
		t.Fatalf("unexpected mapped output: %s", s)
	}
}

func TestMapOpenAIChatCompletionsToGeminiGenerateContentResponse_Basic(t *testing.T) {
	in := []byte(`{
  "choices":[{"index":0,"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}],
  "usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}
}`)
	out, err := MapOpenAIChatCompletionsToGeminiGenerateContentResponse(in)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := string(out)
	if !containsAll(s, `"candidates"`, `"finishReason":"STOP"`, `"parts":[{"text":"hello"}]`, `"usageMetadata"`) {
		t.Fatalf("unexpected mapped output: %s", s)
	}
}

func TestMapOpenAIChatCompletionsToGeminiGenerateContentRequest_Basic(t *testing.T) {
	in := []byte(`{
  "model":"gemini-2.0-flash",
  "messages":[
    {"role":"system","content":"be concise"},
    {"role":"user","content":"hi"}
  ],
  "max_tokens":32,
  "temperature":0.2,
  "top_p":0.9
}`)
	var obj map[string]any
	if err := json.Unmarshal(in, &obj); err != nil {
		t.Fatalf("unexpected unmarshal error: %v", err)
	}
	outObj, err := MapOpenAIChatCompletionsToGeminiGenerateContentRequestObject(obj)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	out, err := json.Marshal(outObj)
	if err != nil {
		t.Fatalf("unexpected marshal error: %v", err)
	}
	s := string(out)
	if !containsAll(s, `"model":"gemini-2.0-flash"`, `"system_instruction"`, `"contents"`, `"maxOutputTokens":32`) {
		t.Fatalf("unexpected mapped output: %s", s)
	}
}

func TestMapGeminiGenerateContentToOpenAIChatCompletionsResponse_Basic(t *testing.T) {
	in := []byte(`{
  "candidates":[{"index":0,"finishReason":"STOP","content":{"role":"model","parts":[{"text":"hello"}]}}],
  "usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":4,"totalTokenCount":7},
  "modelVersion":"gemini-2.0-flash"
}`)
	out, err := MapGeminiGenerateContentToOpenAIChatCompletionsResponse(in)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := string(out)
	if !containsAll(s, `"object":"chat.completion"`, `"model":"gemini-2.0-flash"`, `"content":"hello"`, `"total_tokens":7`) {
		t.Fatalf("unexpected mapped output: %s", s)
	}
}

func TestMapGeminiGenerateContentToOpenAIChatCompletionsResponse_UsageFallbackWithoutTotal(t *testing.T) {
	in := []byte(`{
  "candidates":[{"index":0,"finishReason":"STOP","content":{"role":"model","parts":[{"text":"hello"}]}}],
  "usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":4},
  "modelVersion":"gemini-2.0-flash"
}`)
	out, err := MapGeminiGenerateContentToOpenAIChatCompletionsResponse(in)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := string(out)
	if !containsAll(s, `"prompt_tokens":3`, `"completion_tokens":4`, `"total_tokens":7`) {
		t.Fatalf("unexpected mapped output: %s", s)
	}
}

// TestMapGeminiGenerateContentToOpenAIChatCompletionsResponse_ToolUsePromptTokens verifies
// that toolUsePromptTokenCount is included in prompt_tokens and not leaked into completion_tokens.
// Gemini formula: totalTokenCount = promptTokenCount + toolUsePromptTokenCount + candidatesTokenCount.
func TestMapGeminiGenerateContentToOpenAIChatCompletionsResponse_ToolUsePromptTokens(t *testing.T) {
	in := []byte(`{
  "candidates":[{"index":0,"finishReason":"STOP","content":{"role":"model","parts":[{"text":"ok"}]}}],
  "usageMetadata":{
    "promptTokenCount":10,
    "toolUsePromptTokenCount":25,
    "candidatesTokenCount":50,
    "totalTokenCount":85
  }
}`)
	out, err := MapGeminiGenerateContentToOpenAIChatCompletionsResponse(in)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := string(out)
	// prompt_tokens must include toolUsePromptTokenCount (10+25=35)
	if !containsAll(s, `"prompt_tokens":35`, `"completion_tokens":50`, `"total_tokens":85`) {
		t.Fatalf("toolUsePromptTokenCount not counted in prompt_tokens: %s", s)
	}
}

// TestMapGeminiGenerateContentToOpenAIChatCompletionsResponse_PromptTokensDetailsNetCache verifies
// that prompt_tokens_details uses NET (non-cached) counts for text/image/audio tokens so that
// cached_tokens + text_tokens + image_tokens + audio_tokens = prompt_tokens (OpenAI additive breakdown).
func TestMapGeminiGenerateContentToOpenAIChatCompletionsResponse_PromptTokensDetailsNetCache(t *testing.T) {
	in := []byte(`{
  "candidates":[{"index":0,"finishReason":"STOP","content":{"role":"model","parts":[{"text":"ok"}]}}],
  "usageMetadata":{
    "promptTokenCount":430,
    "candidatesTokenCount":396,
    "totalTokenCount":1059,
    "cachedContentTokenCount":100,
    "cacheTokensDetails":[
      {"modality":"TEXT","tokenCount":60},
      {"modality":"IMAGE","tokenCount":40}
    ],
    "promptTokensDetails":[
      {"modality":"TEXT","tokenCount":200},
      {"modality":"IMAGE","tokenCount":150},
      {"modality":"AUDIO","tokenCount":80}
    ],
    "thoughtsTokenCount":233
  }
}`)
	out, err := MapGeminiGenerateContentToOpenAIChatCompletionsResponse(in)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := string(out)
	// cached_tokens=100, image=150-40=110 (net), audio=80-0=80; text_tokens not a standard chat.completions field
	if !containsAll(s, `"cached_tokens":100`, `"image_tokens":110`, `"audio_tokens":80`) {
		t.Fatalf("prompt_tokens_details not NET of cache: %s", s)
	}
	if strings.Contains(s, `"text_tokens"`) {
		t.Fatalf("text_tokens should not appear in chat.completions prompt_tokens_details: %s", s)
	}
}

// TestMapGeminiGenerateContentToOpenAIChatCompletionsResponse_CompletionTokensDetailsImageTokens
// verifies that image_tokens appears in completion_tokens_details when candidatesTokensDetails
// contains an IMAGE modality entry, so callers can identify image output token usage.
func TestMapGeminiGenerateContentToOpenAIChatCompletionsResponse_CompletionTokensDetailsImageTokens(t *testing.T) {
	in := []byte(`{
  "candidates":[{"index":0,"finishReason":"STOP","content":{"role":"model","parts":[{"text":"ok"}]}}],
  "usageMetadata":{
    "promptTokenCount":430,
    "candidatesTokenCount":903,
    "totalTokenCount":2890,
    "cachedContentTokenCount":100,
    "cacheTokensDetails":[
      {"modality":"TEXT","tokenCount":60},
      {"modality":"IMAGE","tokenCount":40}
    ],
    "promptTokensDetails":[
      {"modality":"TEXT","tokenCount":200},
      {"modality":"IMAGE","tokenCount":150},
      {"modality":"AUDIO","tokenCount":80}
    ],
    "candidatesTokensDetails":[
      {"modality":"TEXT","tokenCount":583},
      {"modality":"IMAGE","tokenCount":320}
    ],
    "thoughtsTokenCount":1557
  }
}`)
	out, err := MapGeminiGenerateContentToOpenAIChatCompletionsResponse(in)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := string(out)
	if !containsAll(s, `"reasoning_tokens":1557`, `"image_tokens":320`) {
		t.Fatalf("completion_tokens_details missing reasoning_tokens or image_tokens: %s", s)
	}
	if strings.Contains(s, `"text_tokens"`) {
		t.Fatalf("text_tokens should not appear in completion_tokens_details: %s", s)
	}
}

// TestMapGeminiGenerateContentToOpenAIChatCompletionsResponse_ToolUseTokensFallback verifies
// the fallback branch (no totalTokenCount) also includes toolUsePromptTokenCount in prompt_tokens.
func TestMapGeminiGenerateContentToOpenAIChatCompletionsResponse_ToolUseTokensFallback(t *testing.T) {
	in := []byte(`{
  "candidates":[{"index":0,"finishReason":"STOP","content":{"role":"model","parts":[{"text":"ok"}]}}],
  "usageMetadata":{
    "promptTokenCount":10,
    "toolUsePromptTokenCount":20,
    "candidatesTokenCount":60
  }
}`)
	out, err := MapGeminiGenerateContentToOpenAIChatCompletionsResponse(in)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := string(out)
	// prompt=10+20=30, completion=60, total=90
	if !containsAll(s, `"prompt_tokens":30`, `"completion_tokens":60`, `"total_tokens":90`) {
		t.Fatalf("toolUsePromptTokenCount not counted in fallback branch: %s", s)
	}
}

func TestMapGeminiFinishToOpenAI(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		finish       string
		hasToolCalls bool
		want         string
	}{
		{name: "empty", want: ""},
		{name: "stop", finish: "STOP", want: "stop"},
		{name: "max tokens", finish: "MAX_TOKENS", want: "length"},
		{name: "safety", finish: "SAFETY", want: "content_filter"},
		{name: "image safety", finish: "IMAGE_SAFETY", want: "content_filter"},
		{name: "unknown", finish: "OTHER", want: "stop"},
		{name: "unfinished tool call", hasToolCalls: true, want: ""},
		{name: "tool calls", finish: "STOP", hasToolCalls: true, want: "tool_calls"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := mapGeminiFinishToOpenAI(tt.finish, tt.hasToolCalls); got != tt.want {
				t.Fatalf("mapGeminiFinishToOpenAI(%q, %v)=%q want=%q", tt.finish, tt.hasToolCalls, got, tt.want)
			}
		})
	}
}
