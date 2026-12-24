package requesttransform

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	"github.com/r9s-ai/open-next-router/onr-core/pkg/dslconfig"
	"github.com/r9s-ai/open-next-router/onr-core/pkg/dslmeta"
)

func TestApply_JSONOpsThenReqMap(t *testing.T) {
	t.Parallel()

	meta := &dslmeta.Meta{DSLModelMapped: "gpt-4.1"}
	body := []byte(`{"model":"gpt-4o-mini","messages":[{"role":"system","content":"You are helpful."},{"role":"user","content":"hello"}],"metadata":{"trace_id":"req-transform"}}`)
	value := map[string]any{
		"model": "gpt-4o-mini",
		"messages": []any{
			map[string]any{"role": "system", "content": "You are helpful."},
			map[string]any{"role": "user", "content": "hello"},
		},
		"metadata": map[string]any{"trace_id": "req-transform"},
	}

	result, err := Apply(meta, "application/json", body, value, &dslconfig.RequestTransform{
		JSONOps: []dslconfig.JSONOp{
			{Op: "json_set", Path: "$.metadata.origin", ValueExpr: `"dsl"`},
		},
		ReqMapMode: "openai_chat_to_openai_responses",
	}, ApplyOptions{})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	root := result.Value
	if root == nil {
		t.Fatalf("Value = nil")
	}
	if _, exists := root["messages"]; exists {
		t.Fatalf("messages should be removed after req_map, got=%v", root)
	}
	if got, want := root["model"], "gpt-4.1"; got != want {
		t.Fatalf("model=%v want=%v", got, want)
	}
	metaMap, _ := root["metadata"].(map[string]any)
	if got, want := metaMap["origin"], "dsl"; got != want {
		t.Fatalf("metadata.origin=%v want=%v", got, want)
	}
}

func TestApply_AfterReqMapJSONOpsRunAfterReqMap(t *testing.T) {
	t.Parallel()

	body := []byte(`{"model":"claude-3-5-sonnet-20241022","messages":[{"role":"user","content":"hello"}]}`)
	value := map[string]any{
		"model":    "claude-3-5-sonnet-20241022",
		"messages": []any{map[string]any{"role": "user", "content": "hello"}},
	}

	result, err := Apply(&dslmeta.Meta{}, "application/json", body, value, &dslconfig.RequestTransform{
		ReqMapMode: "openai_chat_to_anthropic_messages",
		AfterReqMapJSONOps: []dslconfig.JSONOp{
			{Op: "json_set", Path: "$.anthropic_version", ValueExpr: `"bedrock-2023-05-31"`},
		},
	}, ApplyOptions{})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if got, want := result.Root["anthropic_version"], "bedrock-2023-05-31"; got != want {
		t.Fatalf("anthropic_version=%v want=%v", got, want)
	}
	if _, exists := result.Root["messages"]; !exists {
		t.Fatalf("expected mapped anthropic messages root, got=%v", result.Root)
	}
}

func TestApply_OpenAIChatImageDataURLToClaudeBase64Source(t *testing.T) {
	t.Parallel()

	body := []byte(`{"model":"claude","messages":[{"role":"user","content":[{"type":"text","text":"describe"},{"type":"image_url","image_url":{"url":"data:image/png;base64,abcd"}}]}]}`)
	result, err := Apply(&dslmeta.Meta{}, "application/json", body, nil, &dslconfig.RequestTransform{
		ReqMapMode: "openai_chat_to_anthropic_messages",
	}, ApplyOptions{})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	messages, ok := result.Root["messages"].([]any)
	if !ok || len(messages) != 1 {
		t.Fatalf("messages=%#v", result.Root["messages"])
	}
	message, ok := messages[0].(map[string]any)
	if !ok {
		t.Fatalf("message=%T", messages[0])
	}
	content, ok := message["content"].([]any)
	if !ok || len(content) != 2 {
		t.Fatalf("content=%#v", message["content"])
	}
	image, ok := content[1].(map[string]any)
	if !ok {
		t.Fatalf("image=%T", content[1])
	}
	source, ok := image["source"].(map[string]any)
	if !ok {
		t.Fatalf("source=%#v", image["source"])
	}
	if got, want := source["type"], "base64"; got != want {
		t.Fatalf("source.type=%v want=%v", got, want)
	}
	if got, want := source["media_type"], "image/png"; got != want {
		t.Fatalf("source.media_type=%v want=%v", got, want)
	}
	if got, want := source["data"], "abcd"; got != want {
		t.Fatalf("source.data=%v want=%v", got, want)
	}
}

func TestApply_AfterReqMapJSONOpsRunAfterJSONOpsWithoutReqMap(t *testing.T) {
	t.Parallel()

	value := map[string]any{"model": "gpt-4o-mini"}
	result, err := Apply(&dslmeta.Meta{}, "application/json", nil, value, &dslconfig.RequestTransform{
		JSONOps: []dslconfig.JSONOp{
			{Op: "json_set", Path: "$.metadata.phase", ValueExpr: `"before"`},
		},
		AfterReqMapJSONOps: []dslconfig.JSONOp{
			{Op: "json_set", Path: "$.metadata.phase", ValueExpr: `"after"`},
		},
	}, ApplyOptions{})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	metadata, ok := result.Root["metadata"].(map[string]any)
	if !ok {
		t.Fatalf("metadata=%T", result.Root["metadata"])
	}
	if got, want := metadata["phase"], "after"; got != want {
		t.Fatalf("metadata.phase=%v want=%v", got, want)
	}
}

func TestApply_ReqMapOnRawBodyWithoutParsedValue(t *testing.T) {
	t.Parallel()

	body := []byte(`{"model":"gpt-4o-mini","messages":[{"role":"user","content":"hello"}]}`)
	result, err := Apply(&dslmeta.Meta{}, "application/json", body, nil, &dslconfig.RequestTransform{
		ReqMapMode: "openai_chat_to_openai_responses",
	}, ApplyOptions{})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if result.Root == nil {
		t.Fatalf("expected parsed root after req_map")
	}
	if _, exists := result.Root["messages"]; exists {
		t.Fatalf("messages should be removed after req_map, got=%v", result.Root)
	}
}

func TestApplyReqMap_RejectsEncodedClientRequest(t *testing.T) {
	t.Parallel()

	_, _, err := ApplyReqMap("openai_chat_to_openai_responses", []byte(`{}`), nil, ApplyOptions{
		ContentEncoding: "gzip",
	})
	if err == nil {
		t.Fatalf("expected encoded request error")
	}
}

func TestApply_MultipartPreservesOriginalBody(t *testing.T) {
	t.Parallel()

	original := []byte("--boundary\r\n...")
	value := map[string]any{"model": "gpt-image-1", "n": "2"}
	result, err := Apply(&dslmeta.Meta{}, "multipart/form-data; boundary=boundary", original, value, &dslconfig.RequestTransform{}, ApplyOptions{})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if string(result.Body) != string(original) {
		t.Fatalf("multipart body changed: %q", string(result.Body))
	}
}

func TestApply_JSONWrapInputTextMarshalsBody(t *testing.T) {
	t.Parallel()

	const prompt = "Generate an image of gray tabby cat hugging an otter with an orange scarf"
	body := []byte(`{"model":"gpt-image-1","input":"` + prompt + `"}`)
	value := map[string]any{
		"model": "gpt-image-1",
		"input": prompt,
	}

	result, err := Apply(&dslmeta.Meta{}, "application/json", body, value, &dslconfig.RequestTransform{
		JSONOps: []dslconfig.JSONOp{
			{Op: "json_wrap_input_text", Path: "$.input"},
		},
	}, ApplyOptions{})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}

	var root map[string]any
	if err := json.Unmarshal(result.Body, &root); err != nil {
		t.Fatalf("unmarshal transformed body: %v", err)
	}
	input, ok := root["input"].([]any)
	if !ok || len(input) != 1 {
		t.Fatalf("input=%T %#v, want one message", root["input"], root["input"])
	}
	message, ok := input[0].(map[string]any)
	if !ok || message["role"] != "user" {
		t.Fatalf("message=%#v", input[0])
	}
	content, ok := message["content"].([]any)
	if !ok || len(content) != 1 {
		t.Fatalf("content=%#v", message["content"])
	}
	block, ok := content[0].(map[string]any)
	if !ok {
		t.Fatalf("block=%#v", content[0])
	}
	if got, want := block["type"], "input_text"; got != want {
		t.Fatalf("type=%v want=%v", got, want)
	}
	if got, want := block["text"], prompt; got != want {
		t.Fatalf("text=%v want=%v", got, want)
	}
}

//gocyclo:ignore
func TestApplyReqMap_OpenAIChatToAnthropicMessages_UsesTypedAnthropicConversion(t *testing.T) {
	t.Parallel()

	body := []byte(`{
		"model":"claude-2",
		"messages":[
			{"role":"system","content":"You are helpful."},
			{"role":"user","content":"hello"},
			{"role":"assistant","content":"I'll call a tool.","tool_calls":[{"id":"call_1","type":"function","function":{"name":"lookup_weather","arguments":"{\"city\":\"Boston\"}"}}]},
			{"role":"tool","tool_call_id":"call_1","content":"sunny"}
		],
		"tools":[
			{"type":"function","function":{"name":"lookup_weather","description":"Lookup weather","parameters":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}}
		],
		"tool_choice":{"type":"function","function":{"name":"lookup_weather"}},
		"max_tokens":999999,
		"fallbacks":[{"model":"claude-fallback","max_tokens":128}],
		"reasoning_effort":"high",
		"stop":["END"],
		"stream":true,
		"user":"user-123"
	}`)

	mappedBody, mappedRoot, err := ApplyReqMap("openai_chat_to_anthropic_messages", body, nil, ApplyOptions{})
	if err != nil {
		t.Fatalf("ApplyReqMap() error = %v", err)
	}
	if len(mappedBody) == 0 {
		t.Fatalf("expected mapped body")
	}

	root := mappedRoot
	if root == nil {
		t.Fatalf("mapped value = nil")
	}
	if got, want := root["model"], "claude-2.1"; got != want {
		t.Fatalf("model=%v want=%v", got, want)
	}
	if got, want := mustInt(t, root["max_tokens"]), 64*1000; got != want {
		t.Fatalf("max_tokens=%v want=%v", got, want)
	}
	if got, want := root["stream"], true; got != want {
		t.Fatalf("stream=%v want=%v", got, want)
	}

	fallbacks, ok := root["fallbacks"].([]any)
	if !ok || len(fallbacks) != 1 {
		t.Fatalf("fallbacks=%v", root["fallbacks"])
	}
	fallback, ok := fallbacks[0].(map[string]any)
	if !ok || fallback["model"] != "claude-fallback" || mustInt(t, fallback["max_tokens"]) != 128 {
		t.Fatalf("fallback=%v", fallbacks[0])
	}

	stopSequences, ok := root["stop_sequences"].([]any)
	if !ok || len(stopSequences) != 1 || stopSequences[0] != "END" {
		t.Fatalf("stop_sequences=%v", root["stop_sequences"])
	}

	metadata, ok := root["metadata"].(map[string]any)
	if !ok {
		t.Fatalf("metadata=%T", root["metadata"])
	}
	if got, want := metadata["user_id"], "user-123"; got != want {
		t.Fatalf("metadata.user_id=%v want=%v", got, want)
	}

	thinking, ok := root["thinking"].(map[string]any)
	if !ok {
		t.Fatalf("thinking=%T", root["thinking"])
	}
	if got, want := thinking["type"], "enabled"; got != want {
		t.Fatalf("thinking.type=%v want=%v", got, want)
	}
	if got, want := mustInt(t, thinking["budget_tokens"]), 16*1024; got != want {
		t.Fatalf("thinking.budget_tokens=%v want=%v", got, want)
	}

	toolChoice, ok := root["tool_choice"].(map[string]any)
	if !ok {
		t.Fatalf("tool_choice=%T", root["tool_choice"])
	}
	if got, want := toolChoice["type"], "tool"; got != want {
		t.Fatalf("tool_choice.type=%v want=%v", got, want)
	}
	if got, want := toolChoice["name"], "lookup_weather"; got != want {
		t.Fatalf("tool_choice.name=%v want=%v", got, want)
	}

	system, ok := root["system"].([]any)
	if !ok || len(system) != 1 {
		t.Fatalf("system=%v", root["system"])
	}
	systemBlock, ok := system[0].(map[string]any)
	if !ok || systemBlock["type"] != "text" || systemBlock["text"] != "You are helpful." {
		t.Fatalf("system block=%v", system[0])
	}

	messages, ok := root["messages"].([]any)
	if !ok || len(messages) != 3 {
		t.Fatalf("messages=%v", root["messages"])
	}

	userMsg, ok := messages[0].(map[string]any)
	if !ok {
		t.Fatalf("user message=%T", messages[0])
	}
	if got, want := userMsg["role"], "user"; got != want {
		t.Fatalf("user role=%v want=%v", got, want)
	}
	userContent := userMsg["content"].([]any)
	userBlock := userContent[0].(map[string]any)
	if got, want := userBlock["type"], "text"; got != want {
		t.Fatalf("user content type=%v want=%v", got, want)
	}
	if got, want := userBlock["text"], "hello"; got != want {
		t.Fatalf("user content text=%v want=%v", got, want)
	}

	assistantMsg := messages[1].(map[string]any)
	assistantContent := assistantMsg["content"].([]any)
	if len(assistantContent) != 2 {
		t.Fatalf("assistant content=%v", assistantContent)
	}
	toolUse := assistantContent[0].(map[string]any)
	if got, want := toolUse["type"], "tool_use"; got != want {
		t.Fatalf("tool_use.type=%v want=%v", got, want)
	}
	if got, want := toolUse["name"], "lookup_weather"; got != want {
		t.Fatalf("tool_use.name=%v want=%v", got, want)
	}

	toolMsg := messages[2].(map[string]any)
	toolContent := toolMsg["content"].([]any)
	toolResult := toolContent[0].(map[string]any)
	if got, want := toolResult["type"], "tool_result"; got != want {
		t.Fatalf("tool_result.type=%v want=%v", got, want)
	}
	if got, want := toolResult["content"], "sunny"; got != want {
		t.Fatalf("tool_result.content=%v want=%v", got, want)
	}
}

func mustInt(t *testing.T, v any) int {
	t.Helper()

	switch n := v.(type) {
	case int:
		return n
	case int8:
		return int(n)
	case int16:
		return int(n)
	case int32:
		return int(n)
	case int64:
		return int(n)
	case float32:
		return int(n)
	case float64:
		return int(n)
	default:
		t.Fatalf("expected numeric value, got %T", v)
		return 0
	}
}

func TestApplyReqMap_StructFirstWrapperModes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		mode      string
		body      string
		assertion func(t *testing.T, root map[string]any)
	}{
		{
			name: "openai chat to gemini",
			mode: "openai_chat_to_gemini_generate_content",
			body: `{
				"model":"gemini-3-pro",
				"messages":[
					{"role":"system","content":"You are helpful."},
					{"role":"assistant","content":"Hi there"},
					{"role":"user","content":"hello"}
				],
				"functions":[
					{"name":"lookup_weather","description":"Lookup weather","parameters":{"type":"object","properties":{"city":{"type":"string"}}}}
				],
				"response_format":{"type":"json_object","json_schema":{"name":"weather","schema":{"type":"object"}}},
				"reasoning_effort":"high",
				"modalities":["text","image"],
				"max_tokens":128
			}`,
			assertion: func(t *testing.T, root map[string]any) {
				t.Helper()
				contents, ok := root["contents"].([]any)
				if !ok {
					t.Fatalf("contents=%T", root["contents"])
				}
				if len(contents) != 2 {
					t.Fatalf("contents len=%d want=2 contents=%v", len(contents), contents)
				}
				// System message must go to system_instruction, not contents.
				sysInstr, ok := root["system_instruction"].(map[string]any)
				if !ok {
					t.Fatalf("system_instruction=%T", root["system_instruction"])
				}
				sysParts, _ := sysInstr["parts"].([]any)
				if len(sysParts) == 0 {
					t.Fatalf("system_instruction.parts is empty")
				}
				assistantMsg := contents[0].(map[string]any)
				if got, want := assistantMsg["role"], "model"; got != want {
					t.Fatalf("assistant role=%v want=%v", got, want)
				}

				tools, ok := root["tools"].([]any)
				if !ok || len(tools) != 1 {
					t.Fatalf("tools=%v", root["tools"])
				}
				generationConfig, ok := root["generationConfig"].(map[string]any)
				if !ok {
					t.Fatalf("generationConfig=%T", root["generationConfig"])
				}
				if got, want := generationConfig["responseMimeType"], "application/json"; got != want {
					t.Fatalf("responseMimeType=%v want=%v", got, want)
				}
				if got, want := mustInt(t, generationConfig["maxOutputTokens"]), 128; got != want {
					t.Fatalf("maxOutputTokens=%v want=%v", got, want)
				}
				responseModalities, ok := generationConfig["responseModalities"].([]any)
				if !ok || len(responseModalities) != 2 || responseModalities[0] != "TEXT" || responseModalities[1] != "IMAGE" {
					t.Fatalf("responseModalities=%v", generationConfig["responseModalities"])
				}
				thinkingConfig, ok := generationConfig["thinkingConfig"].(map[string]any)
				if !ok {
					t.Fatalf("thinkingConfig=%T", generationConfig["thinkingConfig"])
				}
				if got, want := thinkingConfig["thinkingLevel"], "HIGH"; got != want {
					t.Fatalf("thinkingLevel=%v want=%v", got, want)
				}
			},
		},
		{
			name: "anthropic to openai chat",
			mode: "anthropic_to_openai_chat",
			body: `{"model":"claude-sonnet-4-5","max_tokens":1024,"messages":[{"role":"user","content":[{"type":"text","text":"hello"}]}]}`,
			assertion: func(t *testing.T, root map[string]any) {
				t.Helper()
				if got, want := root["model"], "claude-sonnet-4-5"; got != want {
					t.Fatalf("model=%v want=%v", got, want)
				}
				if _, ok := root["messages"].([]any); !ok {
					t.Fatalf("messages=%T", root["messages"])
				}
			},
		},
		{
			name: "gemini to openai chat",
			mode: "gemini_to_openai_chat",
			body: `{"contents":[{"role":"user","parts":[{"text":"hello"}]}]}`,
			assertion: func(t *testing.T, root map[string]any) {
				t.Helper()
				if _, ok := root["messages"].([]any); !ok {
					t.Fatalf("messages=%T", root["messages"])
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mappedBody, mappedRoot, err := ApplyReqMap(tt.mode, []byte(tt.body), nil, ApplyOptions{})
			if err != nil {
				t.Fatalf("ApplyReqMap() error = %v", err)
			}
			if len(mappedBody) == 0 {
				t.Fatalf("expected mapped body")
			}

			root := mappedRoot
			if root == nil {
				t.Fatalf("mapped value = nil")
			}
			if !json.Valid(mappedBody) {
				t.Fatalf("mapped body is not valid json: %s", string(mappedBody))
			}
			tt.assertion(t, root)
		})
	}
}

func TestApplyReqMap_OpenAIChatToGemini_VersionedOptions(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		model          string
		effort         string
		thinkingLevel  string
		thinkingBudget int
		modernFields   bool
	}{
		{name: "Gemini 2.5 uses budget", model: "gemini-2.5-pro", effort: "high", thinkingBudget: 24576},
		{name: "Gemini 3 uses level", model: "gemini-3-pro", effort: "high", thinkingLevel: "HIGH", modernFields: true},
		{name: "Gemini 4 uses level", model: "gemini-4-neon", effort: "high", thinkingLevel: "HIGH", modernFields: true},
		{name: "Gemini 4 none uses low", model: "gemini-4-neon", effort: "none", thinkingLevel: "LOW", modernFields: true},
		{name: "Gemini 4 Neon supports xhigh", model: "gemini-4-neon", effort: "xhigh", thinkingLevel: "XHIGH", modernFields: true},
		{name: "Gemini 4 Carbon caps xhigh at high", model: "gemini-4-carbon", effort: "xhigh", thinkingLevel: "HIGH", modernFields: true},
		{name: "Gemini 3 Pro clamps medium to high", model: "gemini-3-pro-preview", effort: "medium", thinkingLevel: "HIGH", modernFields: true},
		{name: "Gemini 3.1 Pro allows medium", model: "gemini-3.1-pro-preview", effort: "medium", thinkingLevel: "MEDIUM", modernFields: true},
		{name: "Gemini helium codename supports xhigh", model: "gemini-helium", effort: "xhigh", thinkingLevel: "XHIGH", modernFields: true},
		{name: "future numeric version uses current fields", model: "gemini-5-pro", effort: "high", thinkingLevel: "HIGH", modernFields: true},
		{name: "unknown version uses legacy fields", model: "gemini-future", effort: "high"},
		{name: "older version keeps legacy fields", model: "gemini-2.0-flash", effort: "high"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			body := fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,aGVsbG8=","detail":"high"}}]}],"reasoning_effort":%q,"modalities":["text","image"]}`, tt.model, tt.effort)
			_, root, err := ApplyReqMap("openai_chat_to_gemini_generate_content", []byte(body), nil, ApplyOptions{})
			if err != nil {
				t.Fatalf("ApplyReqMap() error = %v", err)
			}
			config, _ := root["generationConfig"].(map[string]any)
			thinking, hasThinking := config["thinkingConfig"].(map[string]any)
			if tt.thinkingLevel == "" && tt.thinkingBudget == 0 {
				if hasThinking {
					t.Fatalf("unexpected thinkingConfig: %v", thinking)
				}
			} else {
				if !hasThinking {
					t.Fatalf("missing thinkingConfig: %v", config)
				}
				if tt.thinkingLevel != "" && thinking["thinkingLevel"] != tt.thinkingLevel {
					t.Fatalf("thinkingLevel=%v want=%s", thinking["thinkingLevel"], tt.thinkingLevel)
				}
				if tt.thinkingBudget != 0 && mustInt(t, thinking["thinkingBudget"]) != tt.thinkingBudget {
					t.Fatalf("thinkingBudget=%v want=%d", thinking["thinkingBudget"], tt.thinkingBudget)
				}
			}
			_, hasModalities := config["responseModalities"]
			if hasModalities != tt.modernFields {
				t.Fatalf("responseModalities present=%t want=%t", hasModalities, tt.modernFields)
			}
			parts := root["contents"].([]any)[0].(map[string]any)["parts"].([]any)
			_, hasResolution := parts[0].(map[string]any)["mediaResolution"]
			if hasResolution != tt.modernFields {
				t.Fatalf("mediaResolution present=%t want=%t", hasResolution, tt.modernFields)
			}
		})
	}
}

// TestApplyReqMap_OpenAIChatToGemini_ParallelToolResults checks that:
//   - parallel role=tool messages are merged into a single user turn (not separate turns)
//   - each functionResponse carries the ID decoded from tool_call_id
//   - the ID is omitted when tool_call_id has no Gemini ID component (plain name)
func TestApplyReqMap_OpenAIChatToGemini_ParallelToolResults(t *testing.T) {
	t.Parallel()

	body := []byte(`{
		"model": "gemini-3-pro",
		"messages": [
			{"role": "user", "content": "What is the weather in Boston and Paris?"},
			{"role": "assistant", "content": null, "tool_calls": [
				{"id": "call_abc123", "type": "function", "function": {"name": "get_weather", "arguments": "{\"city\":\"Boston\"}"}},
				{"id": "call_def456", "type": "function", "function": {"name": "get_weather", "arguments": "{\"city\":\"Paris\"}"}}
			]},
			{"role": "tool", "tool_call_id": "call_abc123", "name": "get_weather", "content": "sunny"},
			{"role": "tool", "tool_call_id": "call_def456", "name": "get_weather", "content": "rainy"}
		]
	}`)

	_, root, err := ApplyReqMap("openai_chat_to_gemini_generate_content", body, nil, ApplyOptions{})
	if err != nil {
		t.Fatalf("ApplyReqMap() error = %v", err)
	}

	contents, ok := root["contents"].([]any)
	if !ok {
		t.Fatalf("contents=%T", root["contents"])
	}
	// Expect: user turn, model turn (tool_calls), user turn (both tool results merged).
	if len(contents) != 3 {
		t.Fatalf("contents len=%d want=3 (user, model, merged-tool-results); contents=%v", len(contents), contents)
	}

	toolTurn, ok := contents[2].(map[string]any)
	if !ok {
		t.Fatalf("tool turn type=%T", contents[2])
	}
	if got := toolTurn["role"]; got != "user" {
		t.Fatalf("tool turn role=%v want=user", got)
	}
	parts, ok := toolTurn["parts"].([]any)
	if !ok || len(parts) != 2 {
		t.Fatalf("tool turn parts len=%d want=2; parts=%v", len(parts), toolTurn["parts"])
	}

	for i, wantID := range []string{"call_abc123", "call_def456"} {
		p, ok := parts[i].(map[string]any)
		if !ok {
			t.Fatalf("part[%d] type=%T", i, parts[i])
		}
		fr, ok := p["functionResponse"].(map[string]any)
		if !ok {
			t.Fatalf("part[%d].functionResponse=%T", i, p["functionResponse"])
		}
		if got := fr["id"]; got != wantID {
			t.Fatalf("part[%d].functionResponse.id=%v want=%v", i, got, wantID)
		}
		if fr["name"] == "" || fr["name"] == nil {
			t.Fatalf("part[%d].functionResponse.name is empty", i)
		}
	}
}

func TestApplyReqMap_OpenAIChatToAnthropicMessages_ResponseFormat(t *testing.T) {
	t.Parallel()

	t.Run("json_schema sets output_config", func(t *testing.T) {
		t.Parallel()
		body := []byte(`{
			"model":"claude-3-5-sonnet-20240620",
			"messages":[{"role":"user","content":"hi"}],
			"max_tokens":128,
			"response_format":{
				"type":"json_schema",
				"json_schema":{"name":"result","schema":{"type":"object","additionalProperties":false}}
			}
		}`)
		_, root, err := ApplyReqMap("openai_chat_to_anthropic_messages", body, nil, ApplyOptions{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		outputConfig, ok := root["output_config"].(map[string]any)
		if !ok {
			t.Fatalf("expected output_config to be set, got %#v", root["output_config"])
		}
		format, ok := outputConfig["format"].(map[string]any)
		if !ok {
			t.Fatalf("expected output_config.format to be set, got %#v", outputConfig["format"])
		}
		if format["type"] != "json_schema" {
			t.Fatalf("expected output_config.format.type=json_schema, got %#v", format["type"])
		}
	})

	t.Run("json_object returns ValidationError", func(t *testing.T) {
		t.Parallel()
		body := []byte(`{
			"model":"claude-3-5-sonnet-20240620",
			"messages":[{"role":"user","content":"hi"}],
			"response_format":{"type":"json_object"}
		}`)
		_, _, err := ApplyReqMap("openai_chat_to_anthropic_messages", body, nil, ApplyOptions{})
		if err == nil {
			t.Fatalf("expected error for json_object, got nil")
		}
		var ve *ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("expected *ValidationError, got %T: %v", err, err)
		}
	})

	t.Run("missing additionalProperties:false returns ValidationError", func(t *testing.T) {
		t.Parallel()
		body := []byte(`{
			"model":"claude-3-5-sonnet-20240620",
			"messages":[{"role":"user","content":"hi"}],
			"response_format":{
				"type":"json_schema",
				"json_schema":{"name":"result","schema":{"type":"object"}}
			}
		}`)
		_, _, err := ApplyReqMap("openai_chat_to_anthropic_messages", body, nil, ApplyOptions{})
		if err == nil {
			t.Fatalf("expected error when additionalProperties is not false, got nil")
		}
		var ve *ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("expected *ValidationError, got %T: %v", err, err)
		}
	})

	t.Run("text type leaves output_config unset", func(t *testing.T) {
		t.Parallel()
		body := []byte(`{
			"model":"claude-3-5-sonnet-20240620",
			"messages":[{"role":"user","content":"hi"}],
			"response_format":{"type":"text"}
		}`)
		_, root, err := ApplyReqMap("openai_chat_to_anthropic_messages", body, nil, ApplyOptions{})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if _, ok := root["output_config"]; ok {
			t.Fatalf("expected no output_config for text format, got %#v", root["output_config"])
		}
	})
}

func TestApplyReqMap_OpenAIChatToAnthropicMessages_FallbackMaxTokensCapped(t *testing.T) {
	// Fallback max_tokens exceeding the fallback model's limit must be capped,
	// mirroring the primary model's max_tokens cap.
	body := []byte(`{
		"model":"claude-opus-4-6",
		"messages":[{"role":"user","content":"hi"}],
		"fallbacks":[{"model":"claude-opus-4-1","max_tokens":999999}]
	}`)
	_, root, err := ApplyReqMap("openai_chat_to_anthropic_messages", body, nil, ApplyOptions{})
	if err != nil {
		t.Fatalf("ApplyReqMap() error = %v", err)
	}
	fallbacks, ok := root["fallbacks"].([]any)
	if !ok || len(fallbacks) != 1 {
		t.Fatalf("fallbacks=%v", root["fallbacks"])
	}
	fb, ok := fallbacks[0].(map[string]any)
	if !ok {
		t.Fatalf("fallback type=%T", fallbacks[0])
	}
	// claude-opus-4-1 has a 32k limit; 999999 must be capped to 32000.
	if got, want := mustInt(t, fb["max_tokens"]), 32*1000; got != want {
		t.Fatalf("fallback max_tokens=%d want=%d", got, want)
	}
}

func TestApplyReqMap_OpenAIChatToAnthropicMessages_FallbackAdaptiveThinkingDowngraded(t *testing.T) {
	// A fallback with adaptive thinking targeting a model that does not support
	// adaptive thinking must be downgraded to enabled/high.
	body := []byte(`{
		"model":"claude-opus-4-6",
		"messages":[{"role":"user","content":"hi"}],
		"fallbacks":[{"model":"claude-haiku-4-5","thinking":{"type":"adaptive","display":"omitted"}}]
	}`)
	_, root, err := ApplyReqMap("openai_chat_to_anthropic_messages", body, nil, ApplyOptions{})
	if err != nil {
		t.Fatalf("ApplyReqMap() error = %v", err)
	}
	fallbacks, ok := root["fallbacks"].([]any)
	if !ok || len(fallbacks) != 1 {
		t.Fatalf("fallbacks=%v", root["fallbacks"])
	}
	fb, ok := fallbacks[0].(map[string]any)
	if !ok {
		t.Fatalf("fallback type=%T", fallbacks[0])
	}
	thinking, ok := fb["thinking"].(map[string]any)
	if !ok {
		t.Fatalf("fallback thinking type=%T", fb["thinking"])
	}
	if got, want := thinking["type"], "enabled"; got != want {
		t.Fatalf("fallback thinking.type=%v want=%v", got, want)
	}
	if got, want := mustInt(t, thinking["budget_tokens"]), 16*1024; got != want {
		t.Fatalf("fallback thinking.budget_tokens=%d want=%d", got, want)
	}
}

func TestApplyReqMap_OpenAIChatToAnthropicMessages_FallbackNullElementFiltered(t *testing.T) {
	body := []byte(`{
		"model":"claude-opus-4-6",
		"messages":[{"role":"user","content":"hi"}],
		"fallbacks":[null]
	}`)
	outBody, _, err := ApplyReqMap("openai_chat_to_anthropic_messages", body, nil, ApplyOptions{})
	if err != nil {
		t.Fatalf("expected nil error for null fallback element, got %v", err)
	}
	var out map[string]any
	if e := json.Unmarshal(outBody, &out); e != nil {
		t.Fatalf("unmarshal output: %v", e)
	}
	if fbs, ok := out["fallbacks"]; ok && fbs != nil {
		if arr, ok := fbs.([]any); ok && len(arr) > 0 {
			t.Fatalf("expected no fallbacks after filtering null, got %v", arr)
		}
	}
}

func TestApplyReqMap_OpenAIChatToAnthropicMessages_FallbackEmptyModelRejected(t *testing.T) {
	body := []byte(`{
		"model":"claude-opus-4-6",
		"messages":[{"role":"user","content":"hi"}],
		"fallbacks":[{"model":""}]
	}`)
	_, _, err := ApplyReqMap("openai_chat_to_anthropic_messages", body, nil, ApplyOptions{})
	if err == nil {
		t.Fatal("expected error for empty fallback model, got nil")
	}
}

func TestApplyReqMap_OpenAIChatToAnthropicMessages_FallbackCreditTokenForwarded(t *testing.T) {
	body := []byte(`{
		"model":"claude-fable-5",
		"messages":[{"role":"user","content":"hi"}],
		"fallback_credit_token":"tok-abc123"
	}`)
	_, root, err := ApplyReqMap("openai_chat_to_anthropic_messages", body, nil, ApplyOptions{})
	if err != nil {
		t.Fatalf("ApplyReqMap() error = %v", err)
	}
	if got, want := root["fallback_credit_token"], "tok-abc123"; got != want {
		t.Fatalf("fallback_credit_token=%v want=%v", got, want)
	}
}

func TestApplyReqMap_OpenAIChatToAnthropicMessages_FallbackCreditTokenAbsentWhenEmpty(t *testing.T) {
	body := []byte(`{
		"model":"claude-fable-5",
		"messages":[{"role":"user","content":"hi"}]
	}`)
	_, root, err := ApplyReqMap("openai_chat_to_anthropic_messages", body, nil, ApplyOptions{})
	if err != nil {
		t.Fatalf("ApplyReqMap() error = %v", err)
	}
	if _, ok := root["fallback_credit_token"]; ok {
		t.Fatalf("fallback_credit_token should be absent when not set, got %v", root["fallback_credit_token"])
	}
}

func TestApplyReqMap_OpenAIVideosToSeedance_BasicPrompt(t *testing.T) {
	t.Parallel()

	body := []byte(`{"prompt":"a cat jumping","seconds":"5","size":"1280x720"}`)
	mappedBody, _, err := ApplyReqMap("openai_videos_to_seedance", body, nil, ApplyOptions{})
	if err != nil {
		t.Fatalf("ApplyReqMap() error = %v", err)
	}
	// Re-unmarshal through JSON to get canonical []any types for assertions.
	var root map[string]any
	if err := json.Unmarshal(mappedBody, &root); err != nil {
		t.Fatalf("unmarshal mapped body: %v", err)
	}
	content, ok := root["content"].([]any)
	if !ok || len(content) == 0 {
		t.Fatalf("expected content array, got %v (%T)", root["content"], root["content"])
	}
	first, ok := content[0].(map[string]any)
	if !ok {
		t.Fatalf("expected first content element to be object, got %T", content[0])
	}
	if got, want := first["text"], "a cat jumping"; got != want {
		t.Fatalf("content[0].text=%v want=%v", got, want)
	}
	if got, want := root["duration"], float64(5); got != want {
		t.Fatalf("duration=%v want=%v", got, want)
	}
	if got, want := root["resolution"], "720p"; got != want {
		t.Fatalf("resolution=%v want=%v", got, want)
	}
}

func TestApplyReqMap_OpenAIVideosToSeedance_MissingPromptError(t *testing.T) {
	t.Parallel()

	body := []byte(`{"seconds":"5"}`)
	_, _, err := ApplyReqMap("openai_videos_to_seedance", body, nil, ApplyOptions{})
	if err == nil {
		t.Fatalf("expected error for missing prompt")
	}
}

func TestApplyReqMap_OpenAIVideosToSeedance_PromptOnlyNoOptionalFields(t *testing.T) {
	t.Parallel()

	body := []byte(`{"prompt":"sunset over ocean"}`)
	_, root, err := ApplyReqMap("openai_videos_to_seedance", body, nil, ApplyOptions{})
	if err != nil {
		t.Fatalf("ApplyReqMap() error = %v", err)
	}
	if _, ok := root["duration"]; ok {
		t.Fatalf("duration should be absent when seconds not provided, got %v", root["duration"])
	}
	if _, ok := root["resolution"]; ok {
		t.Fatalf("resolution should be absent when size not provided, got %v", root["resolution"])
	}
}

func TestApply_OpenAIVideosToSeedance_ModelCarriedThrough(t *testing.T) {
	t.Parallel()

	// Simulate the full Apply pipeline: DSLModelMapped rewrites model in the
	// root before req_map runs; the mapper must carry it into the output body.
	meta := &dslmeta.Meta{DSLModelMapped: "doubao-seedance-01-pro"}
	body := []byte(`{"model":"doubao-seedance-01-lite","prompt":"a cat jumping","seconds":"5","size":"1280x720"}`)
	value := map[string]any{
		"model":   "doubao-seedance-01-lite",
		"prompt":  "a cat jumping",
		"seconds": "5",
		"size":    "1280x720",
	}

	result, err := Apply(meta, "application/json", body, value, &dslconfig.RequestTransform{
		ReqMapMode: "openai_videos_to_seedance",
	}, ApplyOptions{})
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	var root map[string]any
	if err := json.Unmarshal(result.Body, &root); err != nil {
		t.Fatalf("unmarshal result body: %v", err)
	}
	if got, want := root["model"], "doubao-seedance-01-pro"; got != want {
		t.Errorf("model = %v, want %v (DSLModelMapped must survive req_map)", got, want)
	}
	content, ok := root["content"].([]any)
	if !ok || len(content) == 0 {
		t.Fatalf("content = %v, want non-empty array", root["content"])
	}
}
