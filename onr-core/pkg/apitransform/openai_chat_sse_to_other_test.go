package apitransform

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/r9s-ai/open-next-router/onr-core/pkg/dslconfig"
)

func TestTransformOpenAIChatCompletionsSSEToGeminiSSE(t *testing.T) {
	in := "" +
		"data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hi\"}}]}\n\n" +
		"data: [DONE]\n\n"
	var out bytes.Buffer
	if err := TransformOpenAIChatCompletionsSSEToGeminiSSE(bytes.NewBufferString(in), &out); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := out.String()
	if !containsAll(s, "data: {", "\"candidates\"", "\"text\":\"hi\"") {
		t.Fatalf("unexpected output: %s", s)
	}
}

func TestTransformOpenAIChatCompletionsSSEToClaudeMessagesSSE(t *testing.T) {
	in := "" +
		"data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hello\"}}]}\n\n" +
		"data: [DONE]\n\n"
	var out bytes.Buffer
	if err := TransformOpenAIChatCompletionsSSEToClaudeMessagesSSE(bytes.NewBufferString(in), &out); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := out.String()
	if !containsAll(s, "data: {", "\"content_block_delta\"", "\"text_delta\"", "\"hello\"") {
		t.Fatalf("unexpected output: %s", s)
	}
}

// TestTransformOpenAIChatCompletionsSSEToGeminiSSE_OutputSSEFormat verifies that each
// transformed chunk uses the "data: {...}\n\n" format written via sseDataLine / sseEventLineEnd.
func TestTransformOpenAIChatCompletionsSSEToGeminiSSE_OutputSSEFormat(t *testing.T) {
	in := "" +
		"data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hi\"}}]}\n\n" +
		"data: [DONE]\n\n"
	var out bytes.Buffer
	if err := TransformOpenAIChatCompletionsSSEToGeminiSSE(bytes.NewBufferString(in), &out); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, chunk := range strings.Split(out.String(), "\n\n") {
		if chunk = strings.TrimSpace(chunk); chunk == "" {
			continue
		}
		if !strings.HasPrefix(chunk, "data: ") {
			t.Fatalf("chunk missing \"data: \" prefix: %q", chunk)
		}
	}
}

// TestTransformOpenAIChatCompletionsSSEToClaudeMessagesSSE_TooManyLinesPerEvent verifies that
// transformOpenAIChatSSE returns ErrSSETooManyLines when a single event carries more data: lines
// than MaxSSELinesPerEvent.
func TestTransformOpenAIChatCompletionsSSEToClaudeMessagesSSE_TooManyLinesPerEvent(t *testing.T) {
	orig := dslconfig.MaxSSELinesPerEvent
	dslconfig.MaxSSELinesPerEvent = 1
	defer func() { dslconfig.MaxSSELinesPerEvent = orig }()

	// Two data: lines in one event exceeds the limit of 1.
	in := "data: x\ndata: y\n\n"
	var out bytes.Buffer
	err := TransformOpenAIChatCompletionsSSEToClaudeMessagesSSE(bytes.NewBufferString(in), &out)
	if !errors.Is(err, dslconfig.ErrSSETooManyLines) {
		t.Fatalf("expected ErrSSETooManyLines, got: %v", err)
	}
}

// TestTransformOpenAIChatCompletionsSSEToClaudeMessagesSSE_EventTooLarge verifies that
// transformOpenAIChatSSE returns ErrSSEEventTooLarge when a data: payload exceeds
// MaxSSEEventBytes.
func TestTransformOpenAIChatCompletionsSSEToClaudeMessagesSSE_EventTooLarge(t *testing.T) {
	orig := dslconfig.MaxSSEEventBytes
	dslconfig.MaxSSEEventBytes = 5
	defer func() { dslconfig.MaxSSEEventBytes = orig }()

	// 6-byte payload exceeds the 5-byte limit.
	in := "data: hello!\n\n"
	var out bytes.Buffer
	err := TransformOpenAIChatCompletionsSSEToClaudeMessagesSSE(bytes.NewBufferString(in), &out)
	if !errors.Is(err, dslconfig.ErrSSEEventTooLarge) {
		t.Fatalf("expected ErrSSEEventTooLarge, got: %v", err)
	}
}

func TestTransformOpenAIChatCompletionsSSEToClaudeMessagesSSE_IgnoresUsageOnlyTerminalChunk(t *testing.T) {
	in := strings.Join([]string{
		`data: {"choices":[{"index":0,"delta":{"content":"hello"},"finish_reason":null}],"usage":null}`,
		"",
		`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":null}`,
		"",
		`data: {"choices":[],"usage":{"prompt_tokens":12,"completion_tokens":1,"total_tokens":13}}`,
		"",
		`data: [DONE]`,
		"",
	}, "\n")
	var out bytes.Buffer
	if err := TransformOpenAIChatCompletionsSSEToClaudeMessagesSSE(bytes.NewBufferString(in), &out); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := out.String()
	if !containsAll(s, "\"content_block_delta\"", "\"hello\"", "\"message_delta\"", "\"end_turn\"") {
		t.Fatalf("unexpected output: %s", s)
	}
}

// TestTransformOpenAIChatCompletionsSSEToClaudeMessagesSSE_DataFreeEventsBudgetNotAccumulated
// verifies that per-event byte budgets do not accumulate across consecutive data-free events
// (events whose only lines are SSE comments). Without the fix, N×9 bytes leaked from N
// comment-only events cause the payload data: line to exceed the per-event budget.
func TestTransformOpenAIChatCompletionsSSEToClaudeMessagesSSE_DataFreeEventsBudgetNotAccumulated(t *testing.T) {
	orig := dslconfig.MaxSSEEventBytes
	dslconfig.MaxSSEEventBytes = 100
	defer func() { dslconfig.MaxSSEEventBytes = orig }()

	// 3 comment-only events (9 bytes each = 27 accumulated without fix), then a
	// 90-byte data: line. Bug: 27+90=117 > 100. Fix: 0+90=90 ≤ 100.
	in := "" +
		": ev12345\n\n" +
		": ev12345\n\n" +
		": ev12345\n\n" +
		"data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hi\"},\"finish_reason\":null}],\"usage\":null}\n\n" +
		"data: [DONE]\n\n"
	var out bytes.Buffer
	if err := TransformOpenAIChatCompletionsSSEToClaudeMessagesSSE(bytes.NewBufferString(in), &out); err != nil {
		t.Fatalf("unexpected error (byte budget may have accumulated across data-free events): %v", err)
	}
	s := out.String()
	if !containsAll(s, "\"content_block_delta\"", "\"hi\"") {
		t.Fatalf("expected Claude content_block_delta with \"hi\", got: %s", s)
	}
}
