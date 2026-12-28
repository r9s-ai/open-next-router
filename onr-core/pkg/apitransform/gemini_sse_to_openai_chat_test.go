package apitransform

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/r9s-ai/open-next-router/onr-core/pkg/apitypes"
	"github.com/r9s-ai/open-next-router/onr-core/pkg/dslconfig"
)

func TestTransformGeminiSSEToOpenAIChatCompletionsSSE_Basic(t *testing.T) {
	in := "" +
		"data: {\"candidates\":[{\"index\":0,\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"Hi\"}]}}],\"modelVersion\":\"gemini-2.0-flash\"}\n\n" +
		"data: {\"candidates\":[{\"index\":0,\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"!\"}]},\"finishReason\":\"STOP\"}],\"usageMetadata\":{\"promptTokenCount\":1,\"candidatesTokenCount\":2,\"totalTokenCount\":3}}\n\n"

	var out bytes.Buffer
	if err := TransformGeminiSSEToOpenAIChatCompletionsSSE(bytes.NewBufferString(in), &out); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := out.String()
	if !containsAll(s, `"chat.completion.chunk"`, `"role":"assistant"`, `"content":"Hi"`, `"finish_reason":"stop"`) {
		t.Fatalf("unexpected output: %s", s)
	}
	if !containsAll(s, `"usage"`, `"prompt_tokens":1`, `"completion_tokens":2`, `"total_tokens":3`) {
		t.Fatalf("missing usage payload: %s", s)
	}
	if strings.Count(s, "data: [DONE]") != 1 {
		t.Fatalf("expected one DONE, got: %s", s)
	}
}

// TestTransformGeminiSSEToOpenAIChatCompletionsSSE_IgnoresDONEPayload verifies that a
// "data: [DONE]" line in the Gemini input (matched via sseDonePayload) is skipped and
// not parsed as JSON — the transformer still emits exactly one "data: [DONE]" terminator
// of its own at the end, and no chunk contains "[DONE]" as its JSON body.
// TestTransformGeminiSSEToOpenAIChatCompletionsSSE_TooManyLinesPerEvent verifies that
// the Gemini transform returns ErrSSETooManyLines when a single event carries more data:
// lines than MaxSSELinesPerEvent.
// TestTransformGeminiSSEToOpenAIChatCompletionsSSE_ToolUsePromptTokens verifies that
// toolUsePromptTokenCount is included in prompt_tokens and not leaked into completion_tokens
// in the streaming (SSE) path.
func TestTransformGeminiSSEToOpenAIChatCompletionsSSE_ToolUsePromptTokens(t *testing.T) {
	// Gemini: prompt=10, toolUsePrompt=25, candidates=50, total=85
	in := "data: {\"candidates\":[{\"index\":0,\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"ok\"}]},\"finishReason\":\"STOP\"}]," +
		"\"usageMetadata\":{\"promptTokenCount\":10,\"toolUsePromptTokenCount\":25,\"candidatesTokenCount\":50,\"totalTokenCount\":85}}\n\n"

	var out bytes.Buffer
	if err := TransformGeminiSSEToOpenAIChatCompletionsSSE(bytes.NewBufferString(in), &out); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := out.String()
	// prompt_tokens must be 10+25=35, not 10; completion_tokens must be 50, not 75
	if !containsAll(s, `"prompt_tokens":35`, `"completion_tokens":50`, `"total_tokens":85`) {
		t.Fatalf("toolUsePromptTokenCount not counted in SSE prompt_tokens: %s", s)
	}
}

// TestTransformGeminiSSEToOpenAIChatCompletionsSSE_ParallelToolCallsAcrossEvents verifies
// that two distinct function calls arriving in separate SSE events (each at part index 0)
// receive distinct, incrementing tool_calls indices (0 and 1) rather than both colliding
// at index 0. It also checks that Gemini-provided IDs are preserved in the output.
func TestTransformGeminiSSEToOpenAIChatCompletionsSSE_ParallelToolCallsAcrossEvents(t *testing.T) {
	// Two separate events, each carrying one functionCall at part position 0.
	in := "" +
		"data: {\"candidates\":[{\"index\":0,\"content\":{\"role\":\"model\",\"parts\":[{\"functionCall\":{\"name\":\"lookup\",\"args\":{\"city\":\"Boston\"},\"id\":\"call_1\"}}]}}]}\n\n" +
		"data: {\"candidates\":[{\"index\":0,\"content\":{\"role\":\"model\",\"parts\":[{\"functionCall\":{\"name\":\"lookup\",\"args\":{\"city\":\"Paris\"},\"id\":\"call_2\"}}]},\"finishReason\":\"STOP\"}]}\n\n"

	var out bytes.Buffer
	if err := TransformGeminiSSEToOpenAIChatCompletionsSSE(bytes.NewBufferString(in), &out); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := out.String()

	// Both calls must appear; each must carry the right Gemini ID.
	if !containsAll(s, `"call_1"`, `"call_2"`) {
		t.Fatalf("expected both call IDs; got: %s", s)
	}

	// Extract tool_calls index values and verify they are 0 and 1 (not both 0).
	if strings.Count(s, `"index":0`) < 1 {
		t.Fatalf("expected at least one index:0; got: %s", s)
	}
	if !strings.Contains(s, `"index":1`) {
		t.Fatalf("expected index:1 for second call (parallel calls must have distinct indices); got: %s", s)
	}
}

// TestGeminiPartsToContentAndToolCalls_RandomFallbackID verifies that when a part has
// no Gemini-provided functionCall.ID, a non-empty random id is generated and sequential
// indices are assigned correctly.
func TestGeminiPartsToContentAndToolCalls_RandomFallbackID(t *testing.T) {
	t.Parallel()

	parts := []apitypes.Part{
		{FunctionCall: &apitypes.FunctionCall{FunctionName: "lookup"}},
		{FunctionCall: &apitypes.FunctionCall{FunctionName: "lookup"}},
	}
	next := 0
	_, toolCalls := geminiPartsToContentAndToolCalls(parts, &next)

	if len(toolCalls) != 2 {
		t.Fatalf("expected 2 tool calls, got %d", len(toolCalls))
	}
	id0 := toolCalls[0].(apitypes.JSONObject)["id"].(string)
	id1 := toolCalls[1].(apitypes.JSONObject)["id"].(string)
	if id0 == "" || id1 == "" {
		t.Fatalf("expected non-empty ids, got %q and %q", id0, id1)
	}
	if id0 == id1 {
		t.Fatalf("random ids collided: both %q", id0)
	}
	if next != 2 {
		t.Fatalf("counter after 2 calls = %d, want 2", next)
	}
}

func TestTransformGeminiSSEToOpenAIChatCompletionsSSE_TooManyLinesPerEvent(t *testing.T) {
	orig := dslconfig.MaxSSELinesPerEvent
	dslconfig.MaxSSELinesPerEvent = 1
	defer func() { dslconfig.MaxSSELinesPerEvent = orig }()

	// Two data: lines in one event exceeds the limit of 1.
	in := "data: x\ndata: y\n\n"
	var out bytes.Buffer
	err := TransformGeminiSSEToOpenAIChatCompletionsSSE(bytes.NewBufferString(in), &out)
	if !errors.Is(err, dslconfig.ErrSSETooManyLines) {
		t.Fatalf("expected ErrSSETooManyLines, got: %v", err)
	}
}

// TestTransformGeminiSSEToOpenAIChatCompletionsSSE_EventTooLarge verifies that the Gemini
// transform returns ErrSSEEventTooLarge when a data: payload exceeds MaxSSEEventBytes.
func TestTransformGeminiSSEToOpenAIChatCompletionsSSE_EventTooLarge(t *testing.T) {
	orig := dslconfig.MaxSSEEventBytes
	dslconfig.MaxSSEEventBytes = 5
	defer func() { dslconfig.MaxSSEEventBytes = orig }()

	// 6-byte payload exceeds the 5-byte limit.
	in := "data: hello!\n\n"
	var out bytes.Buffer
	err := TransformGeminiSSEToOpenAIChatCompletionsSSE(bytes.NewBufferString(in), &out)
	if !errors.Is(err, dslconfig.ErrSSEEventTooLarge) {
		t.Fatalf("expected ErrSSEEventTooLarge, got: %v", err)
	}
}

func TestTransformGeminiSSEToOpenAIChatCompletionsSSE_IgnoresDONEPayload(t *testing.T) {
	in := "" +
		"data: {\"candidates\":[{\"index\":0,\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"Hi\"}]},\"finishReason\":\"STOP\"}]}\n\n" +
		"data: [DONE]\n\n"

	var out bytes.Buffer
	if err := TransformGeminiSSEToOpenAIChatCompletionsSSE(bytes.NewBufferString(in), &out); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := out.String()
	if !strings.Contains(s, `"content":"Hi"`) {
		t.Fatalf("expected chunk content, got: %s", s)
	}
	// The transformer emits exactly one [DONE] terminator at the end.
	if strings.Count(s, "data: [DONE]") != 1 {
		t.Fatalf("expected exactly one data: [DONE], got: %s", s)
	}
	// No individual chunk body should be the literal string "[DONE]" (would indicate
	// the input [DONE] was passed through as a JSON payload rather than being skipped).
	for _, line := range strings.Split(s, "\n") {
		if strings.TrimSpace(line) == "data: [DONE]" {
			continue // this is the expected terminal line
		}
		if strings.Contains(line, "[DONE]") {
			t.Fatalf("input [DONE] leaked into non-terminal output line: %q", line)
		}
	}
}

// TestTransformGeminiSSEToOpenAIChatCompletionsSSE_DataFreeEventsBudgetNotAccumulated
// verifies that per-event byte budgets do not accumulate across consecutive data-free events
// (events whose only lines are SSE comments). Without the fix, N×9 bytes leaked from N
// comment-only events cause the payload data: line to exceed the per-event budget.
func TestTransformGeminiSSEToOpenAIChatCompletionsSSE_DataFreeEventsBudgetNotAccumulated(t *testing.T) {
	orig := dslconfig.MaxSSEEventBytes
	dslconfig.MaxSSEEventBytes = 100
	defer func() { dslconfig.MaxSSEEventBytes = orig }()

	// 3 comment-only events (9 bytes each = 27 accumulated without fix), then a
	// 85-byte data: line. Bug: 27+85=112 > 100. Fix: 0+85=85 ≤ 100.
	in := "" +
		": ev12345\n\n" +
		": ev12345\n\n" +
		": ev12345\n\n" +
		"data: {\"candidates\":[{\"index\":0,\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"Hi\"}]}}]}\n\n"
	var out bytes.Buffer
	if err := TransformGeminiSSEToOpenAIChatCompletionsSSE(bytes.NewBufferString(in), &out); err != nil {
		t.Fatalf("unexpected error (byte budget may have accumulated across data-free events): %v", err)
	}
	s := out.String()
	if !strings.Contains(s, `"content":"Hi"`) {
		t.Fatalf("expected OpenAI chunk with content \"Hi\", got: %s", s)
	}
}
