package apitransform

import (
	"bytes"
	"errors"
	"strings"
	"testing"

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
