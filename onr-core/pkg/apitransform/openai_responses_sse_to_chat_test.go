package apitransform

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/r9s-ai/open-next-router/onr-core/pkg/dslconfig"
)

func TestTransformOpenAIResponsesSSEToChatCompletionsSSE_Basic(t *testing.T) {
	in := "" +
		"event: response.output_text.delta\n" +
		"data: {\"delta\":\"Hel\"}\n\n" +
		"event: response.output_text.delta\n" +
		"data: {\"delta\":\"lo\"}\n\n" +
		"event: response.completed\n" +
		"data: {\"response\":{\"id\":\"resp_1\",\"created_at\":1700000000,\"model\":\"gpt-4o-mini\",\"status\":\"completed\",\"output\":[{\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"Hello\"}]}],\"usage\":{\"input_tokens\":1,\"output_tokens\":2,\"total_tokens\":3}}}\n\n"

	var buf bytes.Buffer
	if err := TransformOpenAIResponsesSSEToChatCompletionsSSE(bytes.NewBufferString(in), &buf); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := buf.String()
	if !containsAll(s, "data: {", "\"chat.completion.chunk\"", "\"delta\":{\"content\":\"Hel\"}", "\"delta\":{\"content\":\"lo\"}") {
		t.Fatalf("unexpected chunks: %s", s)
	}
	if !containsAll(s, "\"finish_reason\":\"stop\"", "data: [DONE]") {
		t.Fatalf("missing terminal chunk/DONE: %s", s)
	}
}

func TestTransformOpenAIResponsesSSEToChatCompletionsSSE_ToolCalls(t *testing.T) {
	in := "" +
		"event: response.output_item.added\n" +
		"data: {\"item\":{\"type\":\"function_call\",\"id\":\"item_1\",\"call_id\":\"call_1\",\"name\":\"get_weather\",\"arguments\":\"{\\\"city\\\":\\\"SF\\\"}\"}}\n\n" +
		"event: response.function_call_arguments.delta\n" +
		"data: {\"item_id\":\"item_1\",\"delta\":\"\"}\n\n" +
		"event: response.completed\n" +
		"data: {\"response\":{\"id\":\"resp_1\",\"created_at\":1700000000,\"model\":\"gpt-4o-mini\",\"status\":\"completed\",\"output\":[{\"type\":\"function_call\",\"call_id\":\"call_1\",\"name\":\"get_weather\",\"arguments\":\"{\\\"city\\\":\\\"SF\\\"}\"}],\"usage\":{\"input_tokens\":1,\"output_tokens\":2,\"total_tokens\":3}}}\n\n"

	var buf bytes.Buffer
	if err := TransformOpenAIResponsesSSEToChatCompletionsSSE(bytes.NewBufferString(in), &buf); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := buf.String()
	if !containsAll(s, "\"tool_calls\"", "\"get_weather\"") {
		t.Fatalf("missing tool_calls delta: %s", s)
	}
	if !containsAll(s, "\"finish_reason\":\"tool_calls\"", "data: [DONE]") {
		t.Fatalf("missing tool_calls finish/DONE: %s", s)
	}
}

func TestTransformOpenAIResponsesSSEToChatCompletionsSSE_NoEventLineUsesType(t *testing.T) {
	in := "" +
		"data: {\"type\":\"response.output_text.delta\",\"delta\":\"Hi\"}\n\n" +
		"data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"created_at\":1700000000,\"model\":\"gpt-4o-mini\",\"status\":\"completed\",\"output\":[{\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"Hi\"}]}]}}\n\n"

	var buf bytes.Buffer
	if err := TransformOpenAIResponsesSSEToChatCompletionsSSE(bytes.NewBufferString(in), &buf); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := buf.String()
	if !containsAll(s, "\"delta\":{\"content\":\"Hi\"}", "data: [DONE]") {
		t.Fatalf("unexpected output: %s", s)
	}
}

func TestTransformOpenAIResponsesSSEToChatCompletionsSSE_MultilineData(t *testing.T) {
	in := "" +
		"data: {\"type\":\"response.output_text.delta\",\n" +
		"data: \"delta\":\"Hi\"}\n\n" +
		"data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"created_at\":1700000000,\"model\":\"gpt-4o-mini\",\"status\":\"completed\"}}\n\n"

	var buf bytes.Buffer
	if err := TransformOpenAIResponsesSSEToChatCompletionsSSE(bytes.NewBufferString(in), &buf); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := buf.String()
	if !containsAll(s, "\"delta\":{\"content\":\"Hi\"}", "data: [DONE]") {
		t.Fatalf("unexpected output: %s", s)
	}
}

func TestTransformOpenAIResponsesSSEToChatCompletionsSSE_ToolCallsThenTextFinishesStop(t *testing.T) {
	in := "" +
		"event: response.output_item.added\n" +
		"data: {\"item\":{\"type\":\"function_call\",\"id\":\"item_1\",\"call_id\":\"call_1\",\"name\":\"get_weather\",\"arguments\":\"{}\"}}\n\n" +
		"event: response.output_text.delta\n" +
		"data: {\"delta\":\"Hello\"}\n\n" +
		"event: response.completed\n" +
		"data: {\"response\":{\"id\":\"resp_1\",\"created_at\":1700000000,\"model\":\"gpt-4o-mini\",\"status\":\"completed\",\"output\":[{\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"Hello\"}]}]}}\n\n"

	var buf bytes.Buffer
	if err := TransformOpenAIResponsesSSEToChatCompletionsSSE(bytes.NewBufferString(in), &buf); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := buf.String()
	if !containsAll(s, "\"tool_calls\"", "\"delta\":{\"content\":\"Hello\"}", "\"finish_reason\":\"stop\"") {
		t.Fatalf("unexpected output: %s", s)
	}
	if strings.Contains(s, "\"finish_reason\":\"tool_calls\"") {
		t.Fatalf("should not finish with tool_calls when text exists: %s", s)
	}
}

func TestTransformOpenAIResponsesSSEToChatCompletionsSSE_ArgsDeltaFromPrefix(t *testing.T) {
	in := "" +
		"event: response.output_item.added\n" +
		"data: {\"item\":{\"type\":\"function_call\",\"id\":\"item_1\",\"call_id\":\"call_1\",\"name\":\"f\",\"arguments\":\"{\\\"a\\\":\"}}\n\n" +
		"event: response.output_item.done\n" +
		"data: {\"item\":{\"type\":\"function_call\",\"id\":\"item_1\",\"call_id\":\"call_1\",\"name\":\"f\",\"arguments\":\"{\\\"a\\\":1}\"}}\n\n" +
		"event: response.completed\n" +
		"data: {\"response\":{\"id\":\"resp_1\",\"created_at\":1700000000,\"model\":\"gpt-4o-mini\",\"status\":\"completed\"}}\n\n"

	var buf bytes.Buffer
	if err := TransformOpenAIResponsesSSEToChatCompletionsSSE(bytes.NewBufferString(in), &buf); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := buf.String()
	// First tool call delta may include name; the second should include the tail "1}".
	if !containsAll(s, "\"arguments\":\"{\\\"a\\\":\"", "\"arguments\":\"1}\"") {
		t.Fatalf("unexpected args delta behavior: %s", s)
	}
}

func TestTransformOpenAIResponsesSSEToChatCompletionsSSE_IgnoresMalformedJSON(t *testing.T) {
	in := "" +
		"event: response.output_text.delta\n" +
		"data: {not-json}\n\n" +
		"event: response.output_text.delta\n" +
		"data: {\"delta\":\"OK\"}\n\n" +
		"event: response.completed\n" +
		"data: {\"response\":{\"id\":\"resp_1\",\"created_at\":1700000000,\"model\":\"gpt-4o-mini\",\"status\":\"completed\"}}\n\n"

	var buf bytes.Buffer
	if err := TransformOpenAIResponsesSSEToChatCompletionsSSE(bytes.NewBufferString(in), &buf); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := buf.String()
	if !containsAll(s, "\"delta\":{\"content\":\"OK\"}", "data: [DONE]") {
		t.Fatalf("unexpected output: %s", s)
	}
}

func TestTransformOpenAIResponsesSSEToChatCompletionsSSE_FlushOnEOF(t *testing.T) {
	// No trailing blank line after the last event.
	in := "" +
		"event: response.output_text.delta\n" +
		"data: {\"delta\":\"Hi\"}\n\n" +
		"event: response.completed\n" +
		"data: {\"response\":{\"id\":\"resp_1\",\"created_at\":1700000000,\"model\":\"gpt-4o-mini\",\"status\":\"completed\"}}"

	var buf bytes.Buffer
	if err := TransformOpenAIResponsesSSEToChatCompletionsSSE(bytes.NewBufferString(in), &buf); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := buf.String()
	if !containsAll(s, "\"delta\":{\"content\":\"Hi\"}", "data: [DONE]") {
		t.Fatalf("unexpected output: %s", s)
	}
}

func TestTransformOpenAIResponsesSSEToChatCompletionsSSE_DoneShouldBeLastWhenCompletedComesEarly(t *testing.T) {
	in := "" +
		"event: response.completed\n" +
		"data: {\"response\":{\"id\":\"resp_1\",\"created_at\":1700000000,\"model\":\"gpt-4o-mini\",\"status\":\"completed\",\"output\":[{\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"Hello\"}]}]}}\n\n" +
		"event: response.output_text.delta\n" +
		"data: {\"delta\":\"Hello\"}\n\n"

	var buf bytes.Buffer
	if err := TransformOpenAIResponsesSSEToChatCompletionsSSE(bytes.NewBufferString(in), &buf); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := buf.String()
	if strings.Count(s, "data: [DONE]") != 1 {
		t.Fatalf("DONE should appear exactly once, got output: %s", s)
	}
	deltaPos := strings.Index(s, "\"delta\":{\"content\":\"Hello\"}")
	donePos := strings.LastIndex(s, "data: [DONE]")
	if deltaPos < 0 || donePos < 0 || deltaPos > donePos {
		t.Fatalf("DONE should be emitted after content delta, got output: %s", s)
	}
}

// TestSSEEventParser_FeedLine_NoSpaceAfterColon verifies that bytes.CutPrefix correctly
// parses SSE lines where there is no space between the field name and value (e.g. "event:foo").
func TestSSEEventParser_FeedLine_NoSpaceAfterColon(t *testing.T) {
	p := &sseEventParser{}

	// Feed an event line with no space after "event:"
	ev, ok, err := p.FeedLine([]byte("event:response.output_text.delta"))
	if err != nil || ok || ev != nil {
		t.Fatalf("expected no event yet: ev=%v ok=%v err=%v", ev, ok, err)
	}
	ev, ok, err = p.FeedLine([]byte("data:{\"delta\":\"hi\"}"))
	if err != nil || ok || ev != nil {
		t.Fatalf("expected no event yet after data line: ev=%v ok=%v err=%v", ev, ok, err)
	}
	// blank line flushes the event
	ev, ok, err = p.FeedLine([]byte(""))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !ok || ev == nil {
		t.Fatalf("expected flushed event: ev=%v ok=%v", ev, ok)
	}
	if ev.Event != "response.output_text.delta" {
		t.Fatalf("event name=%q want \"response.output_text.delta\"", ev.Event)
	}
}

// TestSSEEventParser_FeedLine_NonDataLineCountedInBudget verifies that non-data: field
// lines (e.g. event:) are counted toward the per-event byte budget so that the limit
// cannot be bypassed by using many event: or comment lines instead of data: lines.
func TestSSEEventParser_FeedLine_NonDataLineCountedInBudget(t *testing.T) {
	orig := dslconfig.MaxSSEEventBytes
	dslconfig.MaxSSEEventBytes = 20
	defer func() { dslconfig.MaxSSEEventBytes = orig }()

	p := &sseEventParser{}
	// "event: foo" = 10 raw bytes; fits.
	if _, _, err := p.FeedLine([]byte("event: foo")); err != nil {
		t.Fatalf("unexpected error on event: line: %v", err)
	}
	// "event: barbazqux" = 17 raw bytes; 10+17=27 exceeds 20.
	_, _, err := p.FeedLine([]byte("event: barbazqux"))
	if !errors.Is(err, dslconfig.ErrSSEEventTooLarge) {
		t.Fatalf("expected ErrSSEEventTooLarge from non-data: line, got: %v", err)
	}
}

// TestSSEEventParser_FeedLine_TooManyLines verifies that FeedLine returns
// ErrSSETooManyLines when the data: line count within one event exceeds the limit.
func TestSSEEventParser_FeedLine_TooManyLines(t *testing.T) {
	orig := dslconfig.MaxSSELinesPerEvent
	dslconfig.MaxSSELinesPerEvent = 2
	defer func() { dslconfig.MaxSSELinesPerEvent = orig }()

	p := &sseEventParser{}
	for i := 0; i < 2; i++ {
		if _, _, err := p.FeedLine([]byte("data: x")); err != nil {
			t.Fatalf("unexpected error on line %d: %v", i+1, err)
		}
	}
	_, _, err := p.FeedLine([]byte("data: x"))
	if !errors.Is(err, dslconfig.ErrSSETooManyLines) {
		t.Fatalf("expected ErrSSETooManyLines, got: %v", err)
	}
}

// TestSSEEventParser_FeedLine_EventTooLarge verifies that FeedLine returns
// ErrSSEEventTooLarge when the cumulative raw-line bytes within one event exceed the limit.
// The budget counts all non-empty field lines (event:, data:, comments) — not just
// the data: payload — matching sseEventBuf.addLine in the keepalive>0 path.
func TestSSEEventParser_FeedLine_EventTooLarge(t *testing.T) {
	orig := dslconfig.MaxSSEEventBytes
	dslconfig.MaxSSEEventBytes = 20
	defer func() { dslconfig.MaxSSEEventBytes = orig }()

	p := &sseEventParser{}
	// "data: 123456789" = 15 raw bytes; fits within the 20-byte limit.
	if _, _, err := p.FeedLine([]byte("data: 123456789")); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// "data: 123456" = 12 raw bytes; 15+12=27 exceeds MaxSSEEventBytes=20.
	_, _, err := p.FeedLine([]byte("data: 123456"))
	if !errors.Is(err, dslconfig.ErrSSEEventTooLarge) {
		t.Fatalf("expected ErrSSEEventTooLarge, got: %v", err)
	}
}

// TestSSEEventParser_FeedLine_BytesResetAfterFlush verifies that the per-event byte
// counter is reset after a flush so subsequent events are measured independently.
func TestSSEEventParser_FeedLine_BytesResetAfterFlush(t *testing.T) {
	orig := dslconfig.MaxSSEEventBytes
	dslconfig.MaxSSEEventBytes = 20
	defer func() { dslconfig.MaxSSEEventBytes = orig }()

	p := &sseEventParser{}
	// "data: 123456789" = 15 raw bytes; fits within 20.
	if _, _, err := p.FeedLine([]byte("data: 123456789")); err != nil {
		t.Fatalf("unexpected error in first event: %v", err)
	}
	// Empty line flushes the first event and resets the counter.
	if _, _, err := p.FeedLine([]byte("")); err != nil {
		t.Fatalf("unexpected flush error: %v", err)
	}
	// Same 15-byte line in the second event must not fail (counter was reset).
	if _, _, err := p.FeedLine([]byte("data: 123456789")); err != nil {
		t.Fatalf("unexpected error in second event (counter should have reset): %v", err)
	}
}

// TestSSEEventParser_FeedLine_BytesResetAfterDataFreeFlush verifies that the per-event
// byte counter is reset even when a flush produces no event (curData empty). Without
// the fix, bytes from an event:-only line would leak into the next event's budget and
// could cause a spurious ErrSSEEventTooLarge on the following legitimate event.
func TestSSEEventParser_FeedLine_BytesResetAfterDataFreeFlush(t *testing.T) {
	orig := dslconfig.MaxSSEEventBytes
	dslconfig.MaxSSEEventBytes = 25
	defer func() { dslconfig.MaxSSEEventBytes = orig }()

	p := &sseEventParser{}
	// "event: hello" = 13 bytes; feeds an event:-only event (no data:).
	if _, _, err := p.FeedLine([]byte("event: hello")); err != nil {
		t.Fatalf("unexpected error on event: line: %v", err)
	}
	// Blank line flushes with curData empty; must reset curBytes to 0.
	if _, _, err := p.FeedLine([]byte("")); err != nil {
		t.Fatalf("unexpected flush error: %v", err)
	}
	// "data: 123456789" = 15 bytes; fits within 25 on its own.
	// With the bug, 13 (leaked) + 15 = 28 > 25 would trigger ErrSSEEventTooLarge.
	if _, _, err := p.FeedLine([]byte("data: 123456789")); err != nil {
		t.Fatalf("second event rejected after data-free flush (bytes not reset): %v", err)
	}
}

// TestSSEEventParser_FeedLine_BytesResetAfterMultipleDataFreeFlushes verifies that the
// per-event byte counter is reset on every data-free flush, not just the first. Without
// the fix, bytes from N consecutive event:-only events accumulate across boundaries and
// can cause a spurious ErrSSEEventTooLarge on the first line of a later event or on the
// subsequent data: event.
func TestSSEEventParser_FeedLine_BytesResetAfterMultipleDataFreeFlushes(t *testing.T) {
	orig := dslconfig.MaxSSEEventBytes
	dslconfig.MaxSSEEventBytes = 40
	defer func() { dslconfig.MaxSSEEventBytes = orig }()

	p := &sseEventParser{}
	// 3 consecutive events each containing one comment line (": ev12345" = 9 bytes).
	// Without the fix, 3×9=27 leaked bytes cause the data: line of the 4th event
	// (14 bytes) to exceed the 40-byte budget (27+14=41).
	for i := 0; i < 3; i++ {
		if _, _, err := p.FeedLine([]byte(": ev12345")); err != nil {
			t.Fatalf("event %d comment line rejected: %v", i+1, err)
		}
		if _, _, err := p.FeedLine([]byte("")); err != nil {
			t.Fatalf("event %d flush rejected: %v", i+1, err)
		}
	}
	// "data: short_12" = 14 bytes; fits within 40 on its own but not if
	// 27 bytes leaked from the three preceding data-free events.
	if _, _, err := p.FeedLine([]byte("data: short_12")); err != nil {
		t.Fatalf("data line rejected after 3 data-free flushes (bytes not reset): %v", err)
	}
}

func TestIsTerminalStatus(t *testing.T) {
	cases := []struct {
		status string
		want   bool
	}{
		{"completed", true},
		{"incomplete", true},
		{"failed", true},
		{"canceled", true},
		{"cancelled", true},     // British spelling — handled via "cancel"+"led" to avoid misspell linter
		{"COMPLETED", true},     // case-insensitive
		{"  completed  ", true}, // leading/trailing whitespace
		{"in_progress", false},
		{"queued", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isTerminalStatus(tc.status); got != tc.want {
			t.Errorf("isTerminalStatus(%q) = %v, want %v", tc.status, got, tc.want)
		}
	}
}

func TestArgsDeltaFromPrefix(t *testing.T) {
	cases := []struct {
		prev, next string
		want       string
	}{
		{"", `{"a":1}`, `{"a":1}`}, // empty prev: full next
		{`{"a":`, `{"a":1}`, "1}"}, // next extends prev: tail only
		{`{"a":1}`, `{"a":1}`, ""}, // identical: empty delta
		{"abc", "xyz", "xyz"},      // not a prefix: return full next
		{"", "", ""},               // both empty
		{"", "  ", ""},             // whitespace-only next: treated as empty
	}
	for _, tc := range cases {
		got := argsDeltaFromPrefix(tc.prev, tc.next)
		if got != tc.want {
			t.Errorf("argsDeltaFromPrefix(%q, %q) = %q, want %q", tc.prev, tc.next, got, tc.want)
		}
	}
}

func TestTransformOpenAIResponsesSSEToChatCompletionsSSE_CancelledStatus(t *testing.T) {
	// "cancelled" (British spelling) must be treated as a terminal status.
	in := "" +
		"event: response.output_text.delta\n" +
		"data: {\"delta\":\"hi\"}\n\n" +
		"event: response.completed\n" +
		"data: {\"response\":{\"id\":\"resp_1\",\"created_at\":1700000000,\"model\":\"gpt-4o-mini\",\"status\":\"cancelled\"}}\n\n"

	var buf bytes.Buffer
	if err := TransformOpenAIResponsesSSEToChatCompletionsSSE(bytes.NewBufferString(in), &buf); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := buf.String()
	if !containsAll(s, "data: [DONE]") {
		t.Fatalf("cancelled status must produce terminal output: %s", s)
	}
}

// TestTransformOpenAIResponsesSSEToChatCompletionsSSE_WhitespaceEventLineFallsBackToType verifies
// that when the SSE event: line contains only whitespace, the transformer falls back to
// the "type" field in the JSON payload to determine the event name.
func TestTransformOpenAIResponsesSSEToChatCompletionsSSE_WhitespaceEventLineFallsBackToType(t *testing.T) {
	// "event:  " (whitespace only after colon) should be treated as no event name.
	in := "" +
		"event:  \n" +
		"data: {\"type\":\"response.output_text.delta\",\"delta\":\"Hi\"}\n\n" +
		"data: {\"type\":\"response.completed\",\"response\":{\"id\":\"r1\",\"created_at\":1700000000,\"model\":\"gpt-4o-mini\",\"status\":\"completed\"}}\n\n"

	var buf bytes.Buffer
	if err := TransformOpenAIResponsesSSEToChatCompletionsSSE(bytes.NewBufferString(in), &buf); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	s := buf.String()
	if !containsAll(s, "\"delta\":{\"content\":\"Hi\"}", "data: [DONE]") {
		t.Fatalf("expected delta content and DONE, got: %s", s)
	}
}
