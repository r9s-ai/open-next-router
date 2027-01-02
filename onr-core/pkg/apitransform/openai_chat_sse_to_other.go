package apitransform

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"

	"github.com/r9s-ai/open-next-router/onr-core/pkg/dslconfig"
)

// TransformOpenAIChatCompletionsSSEToClaudeMessagesSSE converts OpenAI chat SSE chunks into Claude-style SSE events.
func TransformOpenAIChatCompletionsSSEToClaudeMessagesSSE(r io.Reader, w io.Writer) error {
	return transformOpenAIChatSSE(r, func(payload []byte) ([][]byte, error) {
		events, err := MapOpenAIChatCompletionsChunkToClaudeEventsObject(bytesToObject(payload))
		if err != nil {
			return nil, err
		}
		out := make([][]byte, 0, len(events))
		for _, ev := range events {
			b, err := json.Marshal(ev)
			if err != nil {
				return nil, err
			}
			out = append(out, b)
		}
		return out, nil
	}, w)
}

// TransformOpenAIChatCompletionsSSEToGeminiSSE converts OpenAI chat SSE chunks into Gemini-style SSE responses.
func TransformOpenAIChatCompletionsSSEToGeminiSSE(r io.Reader, w io.Writer) error {
	return transformOpenAIChatSSE(r, func(payload []byte) ([][]byte, error) {
		obj, emit, err := MapOpenAIChatCompletionsChunkToGeminiResponseObject(bytesToObject(payload))
		if err != nil || !emit {
			return nil, err
		}
		b, err := json.Marshal(obj)
		if err != nil {
			return nil, err
		}
		return [][]byte{b}, nil
	}, w)
}

type ssePayloadMapper func(payload []byte) ([][]byte, error)

// transformOpenAIChatSSE reads OpenAI chat SSE frames from r, applies mapper to
// each data payload, and writes the resulting frames to w.
// r and w must be non-nil. mapper must be non-nil and may return multiple output
// payloads per input payload; empty payloads are silently dropped.
func transformOpenAIChatSSE(r io.Reader, mapper ssePayloadMapper, w io.Writer) error {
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

		items, err := mapper(payload)
		if err != nil {
			return err
		}
		for _, item := range items {
			if len(item) == 0 {
				continue
			}
			buf := make([]byte, 0, len(sseDataLine)+len(item)+len(sseEventLineEnd))
			buf = append(buf, sseDataLine...)
			buf = append(buf, item...)
			buf = append(buf, sseEventLineEnd...)
			if _, err := w.Write(buf); err != nil {
				return err
			}
		}
		return nil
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
				return flush()
			}
			return err
		}
	}
}

// bytesToObject parses payload as a JSON object.
// Returns nil if payload is empty, not valid JSON, or not a JSON object.
func bytesToObject(payload []byte) map[string]any {
	var obj map[string]any
	if err := json.Unmarshal(payload, &obj); err != nil {
		return nil
	}
	return obj
}
