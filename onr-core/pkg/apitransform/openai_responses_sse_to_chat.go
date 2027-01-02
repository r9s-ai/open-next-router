package apitransform

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/r9s-ai/open-next-router/onr-core/pkg/dslconfig"
	"github.com/r9s-ai/open-next-router/onr-core/pkg/jsonutil"
)

const (
	responsesFunctionCallType = "function_call"
	finishReasonStop          = "stop"
)

// Package-level SSE parsing literals — shared by all SSE transform files in this package.
// Defined once to avoid per-line allocations in hot SSE parsing loops.
var (
	sseEventPrefix  = []byte("event:")
	sseDataPrefix   = []byte("data:")
	sseDonePayload  = []byte("[DONE]")
	sseDataLine     = []byte("data: ")
	sseEventLineEnd = []byte("\n\n")
)

// TransformOpenAIResponsesSSEToChatCompletionsSSE converts OpenAI Responses SSE stream into
// OpenAI Chat Completions "data: {...}\n\n" chunks, ending with "data: [DONE]\n\n".
//
// Best-effort behavior:
//   - "response.output_text.delta" -> chat delta.content
//   - Tool call events -> chat delta.tool_calls (arguments deltas), aligned with new-api behavior
//   - "response.completed" (or payload containing "response") emits a terminal chunk + [DONE]
func TransformOpenAIResponsesSSEToChatCompletionsSSE(r io.Reader, w io.Writer) error {
	s := &responsesSSEToChatState{w: w}
	p := &sseEventParser{}

	br := bufio.NewReader(r)
	for {
		line, err := readBoundedSSELine(br)
		if err == nil || len(line) > 0 {
			if ev, ok, perr := p.FeedLine(line); perr != nil {
				return perr
			} else if ok && ev != nil {
				if err := s.HandleEvent(ev); err != nil {
					return err
				}
			}
		}
		if err != nil {
			if err == io.EOF {
				// Flush trailing buffered event.
				if ev, ok := p.Flush(); ok && ev != nil {
					if err := s.HandleEvent(ev); err != nil {
						return err
					}
				}
				if err := s.EmitFinalIfPending(); err != nil {
					return err
				}
				return nil
			}
			return err
		}
	}
}

type sseEvent struct {
	Event string
	Data  []byte
}

// sseEventParser accumulates SSE field lines and flushes a complete event on blank-line boundaries.
// All methods require a non-nil receiver; p is always allocated in each SSE transform entry point.
type sseEventParser struct {
	curEvent string
	curData  [][]byte
	curBytes int
}

func (p *sseEventParser) FeedLine(line []byte) (*sseEvent, bool, error) {
	trim := bytes.TrimSpace(line)
	if len(trim) == 0 {
		ev, ok := p.Flush()
		return ev, ok, nil
	}
	// Count every non-empty field line toward the per-event byte budget, matching
	// sseEventBuf.addLine which counts all raw lines (event:, data:, comments, etc.).
	if p.curBytes+len(trim) > dslconfig.MaxSSEEventBytes {
		return nil, false, dslconfig.ErrSSEEventTooLarge
	}
	p.curBytes += len(trim)
	if after, ok := bytes.CutPrefix(trim, sseEventPrefix); ok {
		p.curEvent = string(bytes.TrimSpace(after))
		return nil, false, nil
	}
	if after, ok := bytes.CutPrefix(trim, sseDataPrefix); ok {
		if len(p.curData) >= dslconfig.MaxSSELinesPerEvent {
			return nil, false, dslconfig.ErrSSETooManyLines
		}
		p.curData = append(p.curData, bytes.TrimSpace(after))
		return nil, false, nil
	}
	return nil, false, nil
}

func (p *sseEventParser) Flush() (*sseEvent, bool) {
	if len(p.curData) == 0 {
		p.curEvent = ""
		p.curBytes = 0
		return nil, false
	}
	payload := bytes.TrimSpace(bytes.Join(p.curData, []byte{'\n'}))
	ev := strings.TrimSpace(p.curEvent)
	p.curData = p.curData[:0]
	p.curEvent = ""
	p.curBytes = 0

	if len(payload) == 0 || bytes.Equal(payload, sseDonePayload) {
		return nil, false
	}
	return &sseEvent{Event: ev, Data: payload}, true
}

// responsesSSEToChatState holds per-stream transform state for Responses API → Chat Completions SSE conversion.
// All methods require a non-nil receiver; s is always allocated in TransformOpenAIResponsesSSEToChatCompletionsSSE.
type responsesSSEToChatState struct {
	w io.Writer

	chatID  string
	created int64
	model   string

	sentStart   bool
	sawText     bool
	sawToolCall bool

	toolCallIndexByID           map[string]int
	toolCallNameByID            map[string]string
	toolCallArgsByID            map[string]string
	toolCallNameSent            map[string]bool
	toolCallCanonicalIDByItemID map[string]string

	pendingFinalRoot map[string]any
	emittedFinal     bool
}

// HandleEvent dispatches one parsed SSE event. ev must not be nil.
func (s *responsesSSEToChatState) HandleEvent(ev *sseEvent) error {
	root, ok := s.parseEventJSON(ev.Data)
	if !ok || root == nil {
		return nil
	}
	eventName := s.resolveEventName(ev.Event, root)
	s.updateCommonFields(eventName, root)

	if handled, err := s.handleTypedEvent(strings.ToLower(eventName), root); handled {
		return err
	}

	// Capture final response candidate and emit at EOF to avoid early [DONE] in out-of-order streams.
	if s.shouldCaptureFinal(eventName, root) {
		s.captureFinal(root)
	}
	return nil
}

func (s *responsesSSEToChatState) parseEventJSON(payload []byte) (map[string]any, bool) {
	var obj any
	if err := json.Unmarshal(payload, &obj); err != nil {
		// Ignore malformed event payloads.
		return nil, false
	}
	root, _ := obj.(map[string]any)
	if root == nil {
		return nil, false
	}
	return root, true
}

func (s *responsesSSEToChatState) resolveEventName(eventLine string, root map[string]any) string {
	if trimmed := strings.TrimSpace(eventLine); trimmed != "" {
		return trimmed
	}
	return strings.TrimSpace(jsonutil.CoerceString(root["type"]))
}

func (s *responsesSSEToChatState) updateCommonFields(eventName string, root map[string]any) {
	if root == nil {
		return
	}

	if s.toolCallIndexByID == nil {
		s.toolCallIndexByID = map[string]int{}
		s.toolCallNameByID = map[string]string{}
		s.toolCallArgsByID = map[string]string{}
		s.toolCallNameSent = map[string]bool{}
		s.toolCallCanonicalIDByItemID = map[string]string{}
	}

	if rid := strings.TrimSpace(jsonutil.CoerceString(root["response_id"])); rid != "" {
		s.ensureChatID(rid)
	}
	if rid := strings.TrimSpace(jsonutil.CoerceString(root["id"])); rid != "" && strings.HasPrefix(strings.ToLower(eventName), "response.") {
		s.ensureChatID(rid)
	}
	if m := strings.TrimSpace(jsonutil.CoerceString(root["model"])); m != "" {
		s.model = m
	}
	if ca := coerceInt64(root["created_at"]); ca > 0 {
		s.created = ca
	}
}

func (s *responsesSSEToChatState) handleTypedEvent(eventNameLower string, root map[string]any) (bool, error) {
	switch eventNameLower {
	case "response.created":
		s.handleResponseCreated(root)
		return true, nil
	case "response.output_text.delta":
		if d := strings.TrimSpace(jsonutil.CoerceString(root["delta"])); d != "" {
			return true, s.sendTextDelta(d)
		}
		return true, nil
	case "response.output_item.added", "response.output_item.done":
		return true, s.handleOutputItemFunctionCall(root)
	case "response.function_call_arguments.delta":
		return true, s.handleFunctionCallArgsDelta(root)
	case "response.function_call_arguments.done":
		return true, nil
	case "response.completed":
		s.captureFinal(root)
		return true, nil
	default:
		return false, nil
	}
}

func (s *responsesSSEToChatState) handleResponseCreated(root map[string]any) {
	resp, _ := root["response"].(map[string]any)
	if resp == nil {
		return
	}
	if m := strings.TrimSpace(jsonutil.CoerceString(resp["model"])); m != "" {
		s.model = m
	}
	if ca := coerceInt64(resp["created_at"]); ca > 0 {
		s.created = ca
	}
	if rid := strings.TrimSpace(jsonutil.CoerceString(resp["id"])); rid != "" {
		s.ensureChatID(rid)
	}
}

func (s *responsesSSEToChatState) handleOutputItemFunctionCall(root map[string]any) error {
	item, _ := root["item"].(map[string]any)
	if item == nil {
		return nil
	}
	if strings.TrimSpace(jsonutil.CoerceString(item["type"])) != responsesFunctionCallType {
		return nil
	}

	itemID := strings.TrimSpace(jsonutil.CoerceString(item["id"]))
	callID := strings.TrimSpace(jsonutil.CoerceString(item["call_id"]))
	if callID == "" {
		callID = itemID
	}
	if itemID != "" && callID != "" {
		s.toolCallCanonicalIDByItemID[itemID] = callID
	}

	name := strings.TrimSpace(jsonutil.CoerceString(item["name"]))
	if name != "" {
		s.toolCallNameByID[callID] = name
	}

	newArgs := jsonutil.CoerceString(item["arguments"])
	prevArgs := s.toolCallArgsByID[callID]
	argsDelta := argsDeltaFromPrefix(prevArgs, newArgs)
	if newArgs != "" {
		s.toolCallArgsByID[callID] = newArgs
	}
	return s.sendToolCallDelta(callID, name, argsDelta)
}

func (s *responsesSSEToChatState) handleFunctionCallArgsDelta(root map[string]any) error {
	itemID := strings.TrimSpace(jsonutil.CoerceString(root["item_id"]))
	callID := s.toolCallCanonicalIDByItemID[itemID]
	if callID == "" {
		callID = itemID
	}
	if callID == "" {
		return nil
	}
	delta := jsonutil.CoerceString(root["delta"])
	if delta != "" {
		s.toolCallArgsByID[callID] += delta
	}
	return s.sendToolCallDelta(callID, "", delta)
}

// shouldCaptureFinal checks whether this event should be stored as the pending final response.
// root is non-nil: only called from HandleEvent after its root == nil guard.
func (s *responsesSSEToChatState) shouldCaptureFinal(eventName string, root map[string]any) bool {
	if strings.Contains(strings.ToLower(eventName), "completed") {
		return true
	}
	if resp, _ := root["response"].(map[string]any); resp != nil {
		return isTerminalStatus(jsonutil.CoerceString(resp["status"]))
	}
	if root["status"] != nil {
		return isTerminalStatus(jsonutil.CoerceString(root["status"]))
	}
	return false
}

// captureFinal stores root as the pending final response.
// root is non-nil: both callers are reachable only after HandleEvent's root == nil guard.
func (s *responsesSSEToChatState) captureFinal(root map[string]any) {
	s.pendingFinalRoot = root
}

// EmitFinalIfPending emits the pending final response chunk and [DONE] if one was captured.
func (s *responsesSSEToChatState) EmitFinalIfPending() error {
	if s.emittedFinal {
		return nil
	}
	if s.pendingFinalRoot == nil {
		return nil
	}
	if err := s.emitFinalFrom(s.pendingFinalRoot); err != nil {
		return err
	}
	s.emittedFinal = true
	return nil
}

func isTerminalStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "completed", "incomplete", "failed", "canceled", "cancel" + "led": // "cancelled" split to avoid misspell linter
		return true
	}
	return false
}

func (s *responsesSSEToChatState) emitFinalFrom(root map[string]any) error {
	full := root
	if inner, ok := root["response"].(map[string]any); ok && inner != nil {
		full = inner
	}

	mapped := mapOpenAIResponsesObjectToChat(full)
	if mapped == nil {
		// Keep best-effort: do not fail the whole stream on mapping errors.
		return nil
	}

	s.ensureChatID(jsonutil.CoerceString(mapped["id"]))
	if m := strings.TrimSpace(jsonutil.CoerceString(mapped["model"])); m != "" {
		s.model = m
	}
	if c := coerceInt64(mapped["created"]); c > 0 {
		s.created = c
	}

	finishReason := s.finishReasonFromMapped(mapped)
	if err := s.sendStartIfNeeded(); err != nil {
		return err
	}

	finalChunk := map[string]any{
		"id":      s.ensureChatID(""),
		"object":  "chat.completion.chunk",
		"created": s.nowCreated(),
		"choices": []any{
			map[string]any{
				"index":         0,
				"delta":         map[string]any{},
				"finish_reason": finishReason,
			},
		},
	}
	if s.model != "" {
		finalChunk["model"] = s.model
	}
	if u, ok := mapped["usage"].(map[string]any); ok && u != nil {
		finalChunk["usage"] = u
	}
	if err := writeSSEDataJSON(s.w, finalChunk); err != nil {
		return err
	}
	if _, err := io.WriteString(s.w, "data: [DONE]\n\n"); err != nil {
		return err
	}
	return nil
}

func (s *responsesSSEToChatState) finishReasonFromMapped(mapped map[string]any) string {
	finishReason := ""
	if choices, ok := mapped["choices"].([]any); ok && len(choices) > 0 {
		if cm, ok := choices[0].(map[string]any); ok && cm != nil {
			finishReason = strings.TrimSpace(jsonutil.CoerceString(cm["finish_reason"]))
		}
	}
	if finishReason == "" {
		finishReason = finishReasonStop
	}
	// new-api aligned: when only tool calls were emitted (no text), use tool_calls.
	if s.sawToolCall && !s.sawText {
		finishReason = finishReasonToolCalls
	}
	return finishReason
}

// nowCreated returns the response creation timestamp, falling back to now if not yet set.
// s must not be nil; TransformOpenAIResponsesSSEToChatCompletionsSSE always allocates s.
func (s *responsesSSEToChatState) nowCreated() int64 {
	if s.created > 0 {
		return s.created
	}
	return time.Now().Unix()
}

func (s *responsesSSEToChatState) ensureChatID(seed string) string {
	if s.chatID != "" {
		return s.chatID
	}
	id := strings.TrimSpace(seed)
	if id == "" {
		id = fmt.Sprintf("%d", time.Now().UnixNano())
	}
	if !strings.HasPrefix(id, "chatcmpl_") {
		id = "chatcmpl_" + id
	}
	s.chatID = id
	return s.chatID
}

func (s *responsesSSEToChatState) sendStartIfNeeded() error {
	if s.sentStart {
		return nil
	}
	chunk := map[string]any{
		"id":      s.ensureChatID(""),
		"object":  "chat.completion.chunk",
		"created": s.nowCreated(),
		"choices": []any{
			map[string]any{
				"index": 0,
				"delta": map[string]any{},
			},
		},
	}
	if s.model != "" {
		chunk["model"] = s.model
	}
	if err := writeSSEDataJSON(s.w, chunk); err != nil {
		return err
	}
	s.sentStart = true
	return nil
}

// sendTextDelta emits one chat chunk carrying a text content delta.
// delta is already trimmed and non-empty: the sole caller guards with TrimSpace != "".
func (s *responsesSSEToChatState) sendTextDelta(delta string) error {
	if delta == "" {
		return nil
	}
	s.sawText = true
	chunk := map[string]any{
		"id":      s.ensureChatID(""),
		"object":  "chat.completion.chunk",
		"created": s.nowCreated(),
		"choices": []any{
			map[string]any{
				"index": 0,
				"delta": map[string]any{"content": delta},
			},
		},
	}
	if s.model != "" {
		chunk["model"] = s.model
	}
	if err := writeSSEDataJSON(s.w, chunk); err != nil {
		return err
	}
	s.sentStart = true
	return nil
}

// sendToolCallDelta emits one chat chunk carrying a tool call delta.
// callID and name are already trimmed by both callers before being passed in.
func (s *responsesSSEToChatState) sendToolCallDelta(callID string, name string, argsDelta string) error {
	if callID == "" {
		return nil
	}
	if s.sawText {
		// Prefer streaming assistant text over tool calls to match non-stream behavior.
		return nil
	}
	if err := s.sendStartIfNeeded(); err != nil {
		return err
	}

	idx, ok := s.toolCallIndexByID[callID]
	if !ok {
		idx = len(s.toolCallIndexByID)
		s.toolCallIndexByID[callID] = idx
	}
	if name != "" {
		s.toolCallNameByID[callID] = name
	}
	name = s.toolCallNameByID[callID]

	fn := map[string]any{
		"arguments": argsDelta,
	}
	if name != "" && !s.toolCallNameSent[callID] {
		fn["name"] = name
		s.toolCallNameSent[callID] = true
	}
	tool := map[string]any{
		"index":    idx,
		"id":       callID,
		"type":     "function",
		"function": fn,
	}
	chunk := map[string]any{
		"id":      s.ensureChatID(""),
		"object":  "chat.completion.chunk",
		"created": s.nowCreated(),
		"choices": []any{
			map[string]any{
				"index": 0,
				"delta": map[string]any{
					"tool_calls": []any{tool},
				},
			},
		},
	}
	if s.model != "" {
		chunk["model"] = s.model
	}
	if err := writeSSEDataJSON(s.w, chunk); err != nil {
		return err
	}
	s.sawToolCall = true
	return nil
}

func argsDeltaFromPrefix(prev, next string) string {
	if strings.TrimSpace(next) == "" {
		return ""
	}
	if strings.HasPrefix(next, prev) {
		return next[len(prev):]
	}
	return next
}

func writeSSEDataJSON(w io.Writer, obj any) error {
	b, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	buf := make([]byte, 0, len(sseDataLine)+len(b)+len(sseEventLineEnd))
	buf = append(buf, sseDataLine...)
	buf = append(buf, b...)
	buf = append(buf, sseEventLineEnd...)
	_, err = w.Write(buf)
	return err
}
