package apitransform

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"strconv"
	"strings"
	"time"

	"github.com/r9s-ai/open-next-router/onr-core/pkg/apitypes"
	"github.com/r9s-ai/open-next-router/onr-core/pkg/dslconfig"
)

// TransformGeminiSSEToOpenAIChatCompletionsSSE converts Gemini SSE responses into
// OpenAI chat.completions SSE chunks and appends a final data: [DONE].
func TransformGeminiSSEToOpenAIChatCompletionsSSE(r io.Reader, w io.Writer) error {
	s := &geminiSSEToChatState{
		w:       w,
		chatID:  "chatcmpl_" + strconv.FormatInt(time.Now().UnixNano(), 10),
		created: time.Now().Unix(),
	}

	br := bufio.NewReader(r)
	var dataLines [][]byte
	var dataBytes int
	flush := func() error {
		if len(dataLines) == 0 {
			dataBytes = 0
			return nil
		}
		payload := bytes.TrimSpace(bytes.Join(dataLines, []byte{'\n'}))
		dataLines = dataLines[:0]
		dataBytes = 0
		if len(payload) == 0 || bytes.Equal(payload, sseDonePayload) {
			return nil
		}
		return s.handlePayload(payload)
	}

	for {
		line, err := readBoundedSSELine(br)
		if err == nil || len(line) > 0 {
			trim := bytes.TrimSpace(line)
			if len(trim) == 0 {
				if ferr := flush(); ferr != nil {
					return ferr
				}
			} else {
				// Count every non-empty field line toward the per-event byte budget,
				// matching sseEventBuf.addLine which counts all raw lines.
				if dataBytes+len(trim) > dslconfig.MaxSSEEventBytes {
					return dslconfig.ErrSSEEventTooLarge
				}
				dataBytes += len(trim)
				if after, ok := bytes.CutPrefix(trim, sseDataPrefix); ok {
					chunk := bytes.TrimSpace(after)
					if len(dataLines) >= dslconfig.MaxSSELinesPerEvent {
						return dslconfig.ErrSSETooManyLines
					}
					dataLines = append(dataLines, chunk)
				}
			}
		}
		if err != nil {
			if err == io.EOF {
				if ferr := flush(); ferr != nil {
					return ferr
				}
				return s.emitDone()
			}
			return err
		}
	}
}

type geminiSSEToChatState struct {
	w io.Writer

	chatID  string
	created int64
	model   string
	// candNextIdx maps candidate index → next tool_calls index to assign.
	// Persisted across SSE events so parallel calls in separate events get
	// distinct, incrementing indices within each candidate's choice slot.
	candNextIdx map[int]int
}

func (s *geminiSSEToChatState) handlePayload(payload []byte) error {
	var root apitypes.GenerateContentStreamResponse
	if json.Unmarshal(payload, &root) == nil {
		if m := strings.TrimSpace(root.ModelVersion); m != "" {
			s.model = m
		} else if m := strings.TrimSpace(root.Model); m != "" {
			s.model = m
		}

		if len(root.Candidates) > 0 {
			choices := make([]any, 0, len(root.Candidates))
			for i, cand := range root.Candidates {
				idx := cand.Index
				if idx < 0 {
					idx = i
				}
				if s.candNextIdx == nil {
					s.candNextIdx = make(map[int]int)
				}
				nextIdx := s.candNextIdx[idx]
				content, toolCalls := geminiPartsToContentAndToolCalls(cand.Content.Parts, &nextIdx)
				s.candNextIdx[idx] = nextIdx
				delta := apitypes.JSONObject{
					"role": openAIRoleAssistant,
				}
				if content != "" {
					delta["content"] = content
				}
				if len(toolCalls) > 0 {
					delta["tool_calls"] = toolCalls
				}
				finish := mapGeminiFinishToOpenAI(cand.FinishReason, len(toolCalls) > 0)
				if len(delta) == 1 && finish == "" {
					continue
				}
				choice := apitypes.JSONObject{
					"index": idx,
					"delta": delta,
				}
				if finish != "" {
					choice["finish_reason"] = finish
				}
				choices = append(choices, choice)
			}
			if len(choices) > 0 {
				chunk := apitypes.JSONObject{
					"id":      s.chatID,
					"object":  "chat.completion.chunk",
					"created": s.created,
					"choices": choices,
				}
				if s.model != "" {
					chunk["model"] = s.model
				}
				if usage := geminiUsageToChatChunkUsage(root.UsageMetadata); usage != nil {
					chunk["usage"] = usage
				}
				if err := writeSSEDataJSON(s.w, chunk); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (s *geminiSSEToChatState) emitDone() error {
	if _, err := io.WriteString(s.w, "data: [DONE]\n\n"); err != nil {
		return fmt.Errorf("write done: %w", err)
	}
	return nil
}

// geminiPartsToContentAndToolCalls converts Gemini response parts to an OpenAI text
// content string and tool_calls slice. nextToolCallIdx is the per-candidate counter
// carried across SSE events so that parallel calls in separate events get distinct,
// incrementing indices. Gemini 2.0+ always provides a unique id on each functionCall
// part; when absent (older models), a random id is generated.
func geminiPartsToContentAndToolCalls(parts []apitypes.Part, nextToolCallIdx *int) (string, []any) {
	var b strings.Builder
	toolCalls := make([]any, 0)
	for _, part := range parts {
		// Thought parts have no OpenAI equivalent; token counts are preserved via completion_tokens_details.reasoning_tokens.
		if part.Thought {
			continue
		}
		// Server-side toolCall/toolResponse have no OpenAI chat.completions equivalent; skip them silently.
		if part.ToolCall != nil || part.ToolResponse != nil {
			continue
		}
		// FileData is a request-direction concept (Files API URI); it does not appear in model responses.
		if part.FileData != nil {
			continue
		}
		if part.Text != "" {
			_, _ = b.WriteString(part.Text)
		}
		if part.ExecutableCode != nil && part.ExecutableCode.Code != "" {
			lang := strings.ToLower(part.ExecutableCode.Language)
			_, _ = fmt.Fprintf(&b, "\n```%s\n%s\n```\n", lang, part.ExecutableCode.Code)
		}
		if part.CodeExecutionResult != nil && part.CodeExecutionResult.Output != "" {
			_, _ = b.WriteString(part.CodeExecutionResult.Output)
		}
		if part.FunctionCall != nil && strings.TrimSpace(part.FunctionCall.FunctionName) != "" {
			name := part.FunctionCall.FunctionName
			args := "{}"
			if part.FunctionCall.Arguments != nil {
				if raw, err := json.Marshal(part.FunctionCall.Arguments); err == nil {
					args = string(raw)
				}
			}
			rawCallID := strings.TrimSpace(part.FunctionCall.ID)
			if rawCallID == "" {
				rawCallID = fmt.Sprintf("call_%s_%016x", name, rand.Uint64())
			}
			callID := encodeGeminiToolCallID(rawCallID, part.ThoughtSignature)
			toolCalls = append(toolCalls, apitypes.JSONObject{
				"index": *nextToolCallIdx,
				"id":    callID,
				"type":  chatRoleFunction,
				"function": apitypes.JSONObject{
					"name":      name,
					"arguments": args,
				},
			})
			*nextToolCallIdx++
		}
		if part.InlineData != nil {
			args, err := json.Marshal(apitypes.JSONObject{
				"mime":        part.InlineData.MimeType,
				"data_base64": part.InlineData.Data,
			})
			if err != nil {
				continue
			}
			mediaID := fmt.Sprintf("call_media_%016x", rand.Uint64())
			toolCalls = append(toolCalls, apitypes.JSONObject{
				"index": *nextToolCallIdx,
				"id":    mediaID,
				"type":  chatRoleFunction,
				"function": apitypes.JSONObject{
					"name":      "emit_media",
					"arguments": string(args),
				},
			})
			*nextToolCallIdx++
		}
	}
	return b.String(), toolCalls
}

// geminiUsageToChatChunkUsage maps Gemini UsageMetadata to an OpenAI usage object.
// usage is nil for all intermediate SSE chunks; Gemini only emits usageMetadata on the final chunk.
func geminiUsageToChatChunkUsage(usage *apitypes.UsageMetadata) apitypes.JSONObject {
	if usage == nil {
		return nil
	}
	// toolUsePromptTokenCount is a separate additive input component (not in promptTokenCount);
	// include it in prompt_tokens to match OpenAI semantics where all input tokens are prompt_tokens.
	promptTokens := usage.PromptTokenCount + usage.ToolUsePromptTokenCount
	totalTokens := usage.TotalTokenCount
	var completionTokens int
	if totalTokens > 0 {
		completionTokens = totalTokens - promptTokens
	} else {
		completionTokens = usage.CandidatesTokenCount + usage.ThoughtsTokenCount
		totalTokens = promptTokens + completionTokens
	}
	if completionTokens < 0 {
		completionTokens = 0
	}
	out := apitypes.JSONObject{
		"prompt_tokens":     promptTokens,
		"completion_tokens": completionTokens,
		"total_tokens":      totalTokens,
	}
	// prompt_tokens_details: OpenAI breakdown is additive —
	// cached_tokens + image_tokens + audio_tokens (+ text remainder) = prompt_tokens.
	// image/audio are NET (non-cached) counts; cached_tokens is the complement.
	// text_tokens is not a standard chat.completions field; VIDEO has no OpenAI equivalent.
	promptDetails := apitypes.JSONObject{"cached_tokens": usage.CachedContentTokenCount}
	if v := modalityTokenCount(usage.PromptTokensDetails, "AUDIO") + modalityTokenCount(usage.ToolUsePromptTokensDetails, "AUDIO") - modalityTokenCount(usage.CacheTokensDetails, "AUDIO"); v > 0 {
		promptDetails["audio_tokens"] = v
	}
	if v := modalityTokenCount(usage.PromptTokensDetails, "IMAGE") + modalityTokenCount(usage.ToolUsePromptTokensDetails, "IMAGE") - modalityTokenCount(usage.CacheTokensDetails, "IMAGE"); v > 0 {
		promptDetails["image_tokens"] = v
	}
	out["prompt_tokens_details"] = promptDetails
	// completion_tokens_details: reasoning_tokens, audio_tokens, and image_tokens are included
	// so callers can identify how many completion tokens were spent on each modality.
	// text_tokens is not a standard chat.completions field; VIDEO has no OpenAI equivalent.
	completionDetails := apitypes.JSONObject{"reasoning_tokens": usage.ThoughtsTokenCount}
	if v := modalityTokenCount(usage.CandidatesTokensDetails, "AUDIO"); v > 0 {
		completionDetails["audio_tokens"] = v
	}
	if v := modalityTokenCount(usage.CandidatesTokensDetails, "IMAGE"); v > 0 {
		completionDetails["image_tokens"] = v
	}
	out["completion_tokens_details"] = completionDetails
	return out
}
