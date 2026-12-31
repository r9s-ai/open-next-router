package dslconfig

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/r9s-ai/open-next-router/onr-core/pkg/dslmeta"
	"github.com/stretchr/testify/require"
)

func TestValidateProviderFile_ResponseJSONOpsAndSSEDelIf(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "t.conf")
	require.NoError(t, os.WriteFile(path, []byte(`
syntax "next-router/0.1";

provider "t" {
  defaults {
    upstream_config { base_url = "https://t.example.com"; }
    response {
      json_del "$.usage";
      json_set "$.foo" "bar";
      json_replace "$.model" $request.model event="message_start" event_optional=true max_count=1;
      json_set_if_absent "$.bar" "baz";
      json_rename "$.a" "$.b";
      sse_json_del_if "$.type" "message_delta" "$.usage";
    }
  }
}
`), 0o600))

	pf, err := ValidateProviderFile(path)
	require.NoError(t, err)

	d := pf.Response.Defaults
	require.Len(t, d.JSONOps, 5)
	require.Equal(t, "json_del", d.JSONOps[0].Op)
	require.Equal(t, "$.usage", d.JSONOps[0].Path)
	require.Equal(t, "json_set", d.JSONOps[1].Op)
	require.Equal(t, "$.foo", d.JSONOps[1].Path)
	require.Equal(t, "\"bar\"", d.JSONOps[1].ValueExpr)
	require.Equal(t, "json_replace", d.JSONOps[2].Op)
	require.Equal(t, "$.model", d.JSONOps[2].Path)
	require.Equal(t, "$request.model", d.JSONOps[2].ValueExpr)
	require.Equal(t, "message_start", d.JSONOps[2].Event)
	require.True(t, d.JSONOps[2].EventOptional)
	require.Equal(t, 1, d.JSONOps[2].MaxCount)
	require.Equal(t, "json_set_if_absent", d.JSONOps[3].Op)
	require.Equal(t, "$.bar", d.JSONOps[3].Path)
	require.Equal(t, "\"baz\"", d.JSONOps[3].ValueExpr)
	require.Equal(t, "json_rename", d.JSONOps[4].Op)
	require.Equal(t, "$.a", d.JSONOps[4].FromPath)
	require.Equal(t, "$.b", d.JSONOps[4].ToPath)

	require.Len(t, d.SSEJSONDelIf, 1)
	require.Equal(t, "$.type", d.SSEJSONDelIf[0].CondPath)
	require.Equal(t, "message_delta", d.SSEJSONDelIf[0].Equals)
	require.Equal(t, "$.usage", d.SSEJSONDelIf[0].DelPath)
}

func TestTransformSSEEventDataJSON_EventAndMaxCount(t *testing.T) {
	in := "" +
		"event: message_start\n" +
		"data: {\"message\":{\"model\":\"upstream-1\"}}\n\n" +
		"event: message_delta\n" +
		"data: {\"usage\":{\"output_tokens\":1}}\n\n" +
		"event: message_start\n" +
		"data: {\"message\":{\"model\":\"upstream-2\"}}\n\n" +
		"data: [DONE]\n\n"

	ops := []JSONOp{
		{Op: "json_replace", Path: "$.message.model", ValueExpr: "$request.model", Event: "message_start", MaxCount: 1},
	}

	var out bytes.Buffer
	err := TransformSSEEventDataJSON(
		bytes.NewBufferString(in),
		&out,
		&dslmeta.Meta{OriginModelName: "meta-model"},
		nil,
		ops,
	)
	require.NoError(t, err)

	var payloads []map[string]any
	for _, ev := range bytes.Split(out.Bytes(), []byte("\n\n")) {
		for _, line := range bytes.Split(ev, []byte("\n")) {
			line = bytes.TrimSpace(line)
			if !bytes.HasPrefix(line, []byte("data:")) {
				continue
			}
			raw := bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
			if len(raw) == 0 || bytes.Equal(raw, []byte("[DONE]")) {
				continue
			}
			var obj map[string]any
			require.NoError(t, json.Unmarshal(raw, &obj))
			payloads = append(payloads, obj)
		}
	}
	require.Len(t, payloads, 3)

	msg0 := payloads[0]["message"].(map[string]any)
	require.Equal(t, "meta-model", msg0["model"])
	_, deltaHasMessage := payloads[1]["message"]
	require.False(t, deltaHasMessage)
	msg2 := payloads[2]["message"].(map[string]any)
	require.Equal(t, "upstream-2", msg2["model"])
}

func TestTransformSSEEventDataJSON_JSONOpsEventOptionalFallsBackWhenEventMissing(t *testing.T) {
	in := "" +
		"data: {\"message\":{\"model\":\"upstream-no-event\"},\"drop\":true,\"old\":\"legacy\"}\n\n" +
		"event: message_delta\n" +
		"data: {\"message\":{\"model\":\"upstream-delta\"},\"drop\":true,\"old\":\"legacy\"}\n\n" +
		"event: message_start\n" +
		"data: {\"message\":{\"model\":\"upstream-start\"},\"drop\":true,\"old\":\"legacy\"}\n\n" +
		"data: [DONE]\n\n"

	ops := []JSONOp{
		{Op: "json_replace", Path: "$.message.model", ValueExpr: "$request.model", Event: "message_start", EventOptional: true},
		{Op: "json_set", Path: "$.set_by_rule", ValueExpr: "true", Event: "message_start", EventOptional: true},
		{Op: "json_set_if_absent", Path: "$.message.role", ValueExpr: "\"assistant\"", Event: "message_start", EventOptional: true},
		{Op: "json_del", Path: "$.drop", Event: "message_start", EventOptional: true},
		{Op: "json_rename", FromPath: "$.old", ToPath: "$.new", Event: "message_start", EventOptional: true},
	}

	var out bytes.Buffer
	err := TransformSSEEventDataJSON(
		bytes.NewBufferString(in),
		&out,
		&dslmeta.Meta{OriginModelName: "meta-model"},
		nil,
		ops,
	)
	require.NoError(t, err)

	payloads := responseJSONPayloads(t, out.Bytes())
	require.Len(t, payloads, 3)

	msg0 := payloads[0]["message"].(map[string]any)
	require.Equal(t, "meta-model", msg0["model"])
	require.Equal(t, "assistant", msg0["role"])
	require.Equal(t, true, payloads[0]["set_by_rule"])
	_, hasDrop0 := payloads[0]["drop"]
	require.False(t, hasDrop0)
	require.Equal(t, "legacy", payloads[0]["new"])
	_, hasOld0 := payloads[0]["old"]
	require.False(t, hasOld0)

	msg1 := payloads[1]["message"].(map[string]any)
	require.Equal(t, "upstream-delta", msg1["model"])
	_, hasRole1 := msg1["role"]
	require.False(t, hasRole1)
	_, hasSet1 := payloads[1]["set_by_rule"]
	require.False(t, hasSet1)
	require.Equal(t, true, payloads[1]["drop"])
	require.Equal(t, "legacy", payloads[1]["old"])
	_, hasNew1 := payloads[1]["new"]
	require.False(t, hasNew1)

	msg2 := payloads[2]["message"].(map[string]any)
	require.Equal(t, "meta-model", msg2["model"])
	require.Equal(t, "assistant", msg2["role"])
	require.Equal(t, true, payloads[2]["set_by_rule"])
	_, hasDrop2 := payloads[2]["drop"]
	require.False(t, hasDrop2)
	require.Equal(t, "legacy", payloads[2]["new"])
	_, hasOld2 := payloads[2]["old"]
	require.False(t, hasOld2)
}

func TestValidateProviderFile_ResponseJSONReplaceEventOptionalRequiresEvent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "t.conf")
	require.NoError(t, os.WriteFile(path, []byte(`
syntax "next-router/0.1";

provider "t" {
  defaults {
    upstream_config { base_url = "https://t.example.com"; }
    response {
      json_replace "$.model" $request.model event_optional=true;
    }
  }
}
`), 0o600))

	_, err := ValidateProviderFile(path)
	require.Error(t, err)
	require.Contains(t, err.Error(), "event_optional requires event")
}

func TestValidateProviderFile_ResponseJSONEventOptionalSupportsAllEventScopedJSONOps(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "t.conf")
	require.NoError(t, os.WriteFile(path, []byte(`
syntax "next-router/0.1";

provider "t" {
  defaults {
    upstream_config { base_url = "https://t.example.com"; }
    response {
      json_set "$.model" $request.model event="message_start" event_optional=true;
      json_set_if_absent "$.role" "assistant" event="message_start" event_optional=true;
      json_del "$.usage" event="message_start" event_optional=true;
      json_rename "$.old" "$.new" event="message_start" event_optional=true;
    }
  }
}
`), 0o600))

	pf, err := ValidateProviderFile(path)
	require.NoError(t, err)
	require.Len(t, pf.Response.Defaults.JSONOps, 4)
	for _, op := range pf.Response.Defaults.JSONOps {
		require.Equal(t, "message_start", op.Event)
		require.True(t, op.EventOptional)
	}
}

func TestValidateProviderFile_SSEJSONDelIf_RejectsEmptyEquals(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "t.conf")
	require.NoError(t, os.WriteFile(path, []byte(`
syntax "next-router/0.1";

provider "t" {
  defaults {
    upstream_config { base_url = "https://t.example.com"; }
    response {
      sse_json_del_if "$.type" "" "$.usage";
    }
  }
}
`), 0o600))

	_, err := ValidateProviderFile(path)
	require.Error(t, err)
}

func TestValidateProviderFile_SSECollectWithRespMap(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "t.conf")
	require.NoError(t, os.WriteFile(path, []byte(`
syntax "next-router/0.1";

provider "t" {
  defaults {
    upstream_config { base_url = "https://t.example.com"; }
    response { resp_passthrough; }
  }

  match api = "chat.completions" stream = false {
    response {
      sse_collect openai_responses;
      resp_map openai_responses_to_openai_chat;
    }
  }
}
`), 0o600))

	pf, err := ValidateProviderFile(path)
	require.NoError(t, err)

	stream := false
	d, ok := pf.Response.Select(&dslmeta.Meta{API: "chat.completions", IsStream: stream})
	require.True(t, ok)
	require.Equal(t, "openai_responses", d.SSECollectMode)
	require.Equal(t, "resp_map", d.Op)
	require.Equal(t, "openai_responses_to_openai_chat", d.Mode)
}

func TestValidateProviderFile_SSECollectRejectsStreamTrue(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "t.conf")
	require.NoError(t, os.WriteFile(path, []byte(`
syntax "next-router/0.1";

provider "t" {
  defaults {
    upstream_config { base_url = "https://t.example.com"; }
  }

  match api = "chat.completions" stream = true {
    response {
      sse_collect openai_responses;
    }
  }
}
`), 0o600))

	_, err := ValidateProviderFile(path)
	require.Error(t, err)
	require.Contains(t, err.Error(), "stream = false")
}

func TestValidateProviderFile_SSECollectRejectsSSEParse(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "t.conf")
	require.NoError(t, os.WriteFile(path, []byte(`
syntax "next-router/0.1";

provider "t" {
  defaults {
    upstream_config { base_url = "https://t.example.com"; }
  }

  match api = "chat.completions" stream = false {
    response {
      sse_collect openai_responses;
      sse_parse openai_responses_to_openai_chat_chunks;
    }
  }
}
`), 0o600))

	_, err := ValidateProviderFile(path)
	require.Error(t, err)
	require.Contains(t, err.Error(), "cannot be combined")
}

func TestTransformSSEEventDataJSON_ConditionalDelAndJSONOps(t *testing.T) {
	in := "" +
		"event: message\n" +
		"data: {\"type\":\"message_delta\",\"usage\":{\"input_tokens\":9},\"always\":1}\n\n" +
		"data: {\"type\":\"other\",\"usage\":{\"input_tokens\":1},\"always\":1}\n\n" +
		"data: [DONE]\n\n"

	rules := []SSEJSONDelIfRule{
		{CondPath: "$.type", Equals: "message_delta", DelPath: "$.usage"},
	}
	ops := []JSONOp{
		{Op: "json_del", Path: "$.always"},
	}

	var out bytes.Buffer
	err := TransformSSEEventDataJSON(bytes.NewBufferString(in), &out, &dslmeta.Meta{}, rules, ops)
	require.NoError(t, err)

	s := out.String()
	require.Contains(t, s, "event: message\n")
	require.Contains(t, s, "data: [DONE]\n\n")

	events := bytes.Split(out.Bytes(), []byte("\n\n"))
	var dataJSON [][]byte
	for _, ev := range events {
		lines := bytes.Split(ev, []byte("\n"))
		for _, l := range lines {
			l = bytes.TrimSpace(l)
			if bytes.HasPrefix(l, []byte("data:")) {
				p := bytes.TrimSpace(bytes.TrimPrefix(l, []byte("data:")))
				if len(p) > 0 && !bytes.Equal(p, []byte("[DONE]")) {
					dataJSON = append(dataJSON, p)
				}
			}
		}
	}
	require.Len(t, dataJSON, 2)

	var obj0 map[string]any
	require.NoError(t, json.Unmarshal(dataJSON[0], &obj0))
	require.Equal(t, "message_delta", obj0["type"])
	_, hasUsage0 := obj0["usage"]
	require.False(t, hasUsage0)
	_, hasAlways0 := obj0["always"]
	require.False(t, hasAlways0)

	var obj1 map[string]any
	require.NoError(t, json.Unmarshal(dataJSON[1], &obj1))
	require.Equal(t, "other", obj1["type"])
	_, hasUsage1 := obj1["usage"]
	require.True(t, hasUsage1)
	_, hasAlways1 := obj1["always"]
	require.False(t, hasAlways1)
}

func TestSSEEventDataJSONWriter_MatchesTransformSSEEventDataJSON(t *testing.T) {
	in := "" +
		"event: message\n" +
		"data: {\"type\":\"message_delta\",\"usage\":{\"input_tokens\":9},\"always\":1}\n\n" +
		"data: {\"type\":\"other\",\"usage\":{\"input_tokens\":1},\"always\":1}\n\n" +
		"data: [DONE]\n\n"

	rules := []SSEJSONDelIfRule{{CondPath: "$.type", Equals: "message_delta", DelPath: "$.usage"}}
	ops := []JSONOp{{Op: "json_del", Path: "$.always"}}
	meta := &dslmeta.Meta{}

	var want bytes.Buffer
	require.NoError(t, TransformSSEEventDataJSON(bytes.NewBufferString(in), &want, meta, rules, ops))

	var got bytes.Buffer
	w := NewSSEEventDataJSONWriter(&got, meta, rules, ops)
	_, err := io.Copy(w, bytes.NewBufferString(in))
	require.NoError(t, err)
	require.NoError(t, w.Finish())

	require.Equal(t, want.String(), got.String())
}

func TestSSEEventDataJSONWriter_ChunkedWrites(t *testing.T) {
	in := "" +
		"event: message_start\n" +
		"data: {\"message\":{\"model\":\"upstream-1\"}}\n\n" +
		"data: [DONE]\n\n"

	ops := []JSONOp{{Op: "json_replace", Path: "$.message.model", ValueExpr: "$request.model"}}
	meta := &dslmeta.Meta{OriginModelName: "meta-model"}

	var want bytes.Buffer
	require.NoError(t, TransformSSEEventDataJSON(bytes.NewBufferString(in), &want, meta, nil, ops))

	var got bytes.Buffer
	w := NewSSEEventDataJSONWriter(&got, meta, nil, ops)
	for _, b := range []byte(in) {
		_, werr := w.Write([]byte{b})
		require.NoError(t, werr)
	}
	require.NoError(t, w.Finish())

	require.Equal(t, want.String(), got.String())
}

func TestSSEEventDataJSONWriter_FinishFlushesTrailingEvent(t *testing.T) {
	// No terminal blank line — Finish must flush the buffered event.
	in := "data: {\"type\":\"msg\",\"drop\":true}"

	ops := []JSONOp{{Op: "json_del", Path: "$.drop"}}
	meta := &dslmeta.Meta{}

	var got bytes.Buffer
	w := NewSSEEventDataJSONWriter(&got, meta, nil, ops)
	_, err := w.Write([]byte(in))
	require.NoError(t, err)
	require.NoError(t, w.Finish())

	payloads := responseJSONPayloads(t, got.Bytes())
	require.Len(t, payloads, 1)
	require.Equal(t, "msg", payloads[0]["type"])
	_, hasDrop := payloads[0]["drop"]
	require.False(t, hasDrop)
}

func TestSSEEventDataJSONWriter_CRLFLineEndings(t *testing.T) {
	in := "data: {\"keep\":1,\"remove\":true}\r\n\r\n"

	ops := []JSONOp{{Op: "json_del", Path: "$.remove"}}
	meta := &dslmeta.Meta{}

	var got bytes.Buffer
	w := NewSSEEventDataJSONWriter(&got, meta, nil, ops)
	_, err := w.Write([]byte(in))
	require.NoError(t, err)
	require.NoError(t, w.Finish())

	payloads := responseJSONPayloads(t, got.Bytes())
	require.Len(t, payloads, 1)
	require.Equal(t, float64(1), payloads[0]["keep"])
	_, hasRemove := payloads[0]["remove"]
	require.False(t, hasRemove)
}

// countingWriter records how many Write calls it receives.
type countingWriter struct {
	buf   bytes.Buffer
	calls int
}

func (cw *countingWriter) Write(p []byte) (int, error) {
	cw.calls++
	return cw.buf.Write(p)
}

// TestTransformSSEEventDataJSON_SingleWritePerEvent verifies that each complete SSE
// event results in exactly one Write to the destination, so a flush-on-every-write
// wrapper triggers at most one Flush per event.
func TestTransformSSEEventDataJSON_SingleWritePerEvent(t *testing.T) {
	cases := []struct {
		name     string
		in       string
		ops      []JSONOp
		rules    []SSEJSONDelIfRule
		wantEvts int
	}{
		{
			name: "three events with json ops",
			in: "" +
				"event: message_start\n" +
				"data: {\"type\":\"message_start\"}\n\n" +
				"data: {\"type\":\"message_delta\"}\n\n" +
				"data: [DONE]\n\n",
			ops:      []JSONOp{{Op: "json_del", Path: "$.nonexistent"}},
			wantEvts: 3,
		},
		{
			name: "event with sse_json_del_if rule",
			in: "" +
				"data: {\"type\":\"keep\"}\n\n" +
				"data: {\"type\":\"drop\",\"usage\":1}\n\n",
			rules:    []SSEJSONDelIfRule{{CondPath: "$.type", Equals: "drop", DelPath: "$.usage"}},
			wantEvts: 2,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var cw countingWriter
			err := TransformSSEEventDataJSON(bytes.NewBufferString(tc.in), &cw, &dslmeta.Meta{}, tc.rules, tc.ops)
			require.NoError(t, err)
			require.Equal(t, tc.wantEvts, cw.calls, "must produce exactly one Write per SSE event")
		})
	}
}

// TestSSEEventDataJSONWriter_SingleWritePerEvent mirrors the above for the streaming
// io.Writer interface so both code paths are covered.
func TestSSEEventDataJSONWriter_SingleWritePerEvent(t *testing.T) {
	in := "" +
		"event: message_start\n" +
		"data: {\"type\":\"message_start\"}\n\n" +
		"data: {\"type\":\"message_delta\"}\n\n" +
		"data: [DONE]\n\n"

	ops := []JSONOp{{Op: "json_del", Path: "$.nonexistent"}}
	var cw countingWriter
	w := NewSSEEventDataJSONWriter(&cw, &dslmeta.Meta{}, nil, ops)
	_, err := io.Copy(w, bytes.NewBufferString(in))
	require.NoError(t, err)
	require.NoError(t, w.Finish())
	require.Equal(t, 3, cw.calls, "must produce exactly one Write per SSE event")
}

// TestTransformSSEEventDataJSON_LargeRawEvent verifies that a non-JSON data
// line larger than a typical SSE delta (64 KB) is passed through byte-for-byte
// via writeRaw and produces exactly one Write to the destination.
func TestTransformSSEEventDataJSON_LargeRawEvent(t *testing.T) {
	largeData := strings.Repeat("a", 64*1024)
	in := "data: " + largeData + "\n\ndata: [DONE]\n\n"

	ops := []JSONOp{{Op: "json_del", Path: "$.x"}}
	var cw countingWriter
	err := TransformSSEEventDataJSON(bytes.NewBufferString(in), &cw, &dslmeta.Meta{}, nil, ops)
	require.NoError(t, err)
	// non-JSON event + [DONE] = 2 Write calls
	require.Equal(t, 2, cw.calls, "must produce exactly one Write per SSE event")
	require.Contains(t, cw.buf.String(), largeData)
}

func TestTransformSSEEventDataJSON_AllowsLargeImageEvent(t *testing.T) {
	line := "data: " + strings.Repeat("A", 1*1024*1024) + "\n"
	in := strings.Repeat(line, 5) + "\n"

	err := TransformSSEEventDataJSON(strings.NewReader(in), io.Discard, &dslmeta.Meta{}, nil, nil)
	require.NoError(t, err)
}

// TestTransformSSEEventDataJSON_LargeJSONEvent verifies that a large JSON
// payload (64 KB content field) is transformed correctly via writeNormalizedJSON
// and produces exactly one Write to the destination.
func TestTransformSSEEventDataJSON_LargeJSONEvent(t *testing.T) {
	largeValue := strings.Repeat("x", 64*1024)
	objJSON, err := json.Marshal(map[string]any{"content": largeValue, "drop": true})
	require.NoError(t, err)
	in := "data: " + string(objJSON) + "\n\ndata: [DONE]\n\n"

	ops := []JSONOp{{Op: "json_del", Path: "$.drop"}}
	var cw countingWriter
	require.NoError(t, TransformSSEEventDataJSON(bytes.NewBufferString(in), &cw, &dslmeta.Meta{}, nil, ops))
	// transformed JSON event + [DONE] = 2 Write calls
	require.Equal(t, 2, cw.calls, "must produce exactly one Write per SSE event")

	payloads := responseJSONPayloads(t, cw.buf.Bytes())
	require.Len(t, payloads, 1)
	require.Equal(t, largeValue, payloads[0]["content"])
	_, hasDrop := payloads[0]["drop"]
	require.False(t, hasDrop)
}

// TestTransformSSEEventDataJSON_RejectsLineTooLong verifies that a line
// exceeding MaxSSELineBytes returns ErrSSELineTooLong.
func TestTransformSSEEventDataJSON_RejectsLineTooLong(t *testing.T) {
	orig := MaxSSELineBytes
	MaxSSELineBytes = 10
	defer func() { MaxSSELineBytes = orig }()

	// 11-byte line (without \n) exceeds the limit of 10
	in := strings.Repeat("x", 11) + "\n\n"
	ops := []JSONOp{{Op: "json_del", Path: "$.x"}}
	err := TransformSSEEventDataJSON(bytes.NewBufferString(in), io.Discard, &dslmeta.Meta{}, nil, ops)
	require.ErrorIs(t, err, ErrSSELineTooLong)
}

// TestTransformSSEEventDataJSON_RejectsLineTooLong_NoNewline verifies that the
// limit fires during accumulation for a stream that never sends \n.
// ReadBytes('\n') would allocate the full payload before checking; readBoundedLine
// checks after each fragment so the error fires within one buffer-worth of the limit.
func TestTransformSSEEventDataJSON_RejectsLineTooLong_NoNewline(t *testing.T) {
	orig := MaxSSELineBytes
	MaxSSELineBytes = 10
	defer func() { MaxSSELineBytes = orig }()

	// 11 bytes, no \n at all — stream ends at EOF without a line boundary
	in := strings.Repeat("x", 11)
	ops := []JSONOp{{Op: "json_del", Path: "$.x"}}
	err := TransformSSEEventDataJSON(bytes.NewBufferString(in), io.Discard, &dslmeta.Meta{}, nil, ops)
	require.ErrorIs(t, err, ErrSSELineTooLong)
}

// TestTransformSSEEventDataJSON_RejectsEventTooLarge verifies that an event
// whose accumulated line bytes exceed MaxSSEEventBytes returns ErrSSEEventTooLarge.
func TestTransformSSEEventDataJSON_RejectsEventTooLarge(t *testing.T) {
	orig := MaxSSEEventBytes
	MaxSSEEventBytes = 20
	defer func() { MaxSSEEventBytes = orig }()

	// Two lines totalling 24 bytes (12+1 and 10+1, each counting the stripped \n) > 20
	in := strings.Repeat("a", 12) + "\n" + strings.Repeat("b", 10) + "\n\n"
	ops := []JSONOp{{Op: "json_del", Path: "$.x"}}
	err := TransformSSEEventDataJSON(bytes.NewBufferString(in), io.Discard, &dslmeta.Meta{}, nil, ops)
	require.ErrorIs(t, err, ErrSSEEventTooLarge)
}

// TestSSEEventDataJSONWriter_RejectsLineTooLong verifies that Write returns
// ErrSSELineTooLong when the partial buffer would exceed MaxSSELineBytes.
func TestSSEEventDataJSONWriter_RejectsLineTooLong(t *testing.T) {
	orig := MaxSSELineBytes
	MaxSSELineBytes = 10
	defer func() { MaxSSELineBytes = orig }()

	w := NewSSEEventDataJSONWriter(io.Discard, &dslmeta.Meta{}, nil, nil)
	// 11 bytes without \n — partial accumulation exceeds limit
	_, err := w.Write([]byte(strings.Repeat("x", 11)))
	require.ErrorIs(t, err, ErrSSELineTooLong)
}

// TestSSEEventDataJSONWriter_Write_ReportsConsumedBytesOnError verifies that
// Write returns the number of bytes consumed before an error, not 0.
// When p contains a valid first line followed by an over-limit second line,
// the first line's bytes are reported as consumed so callers do not retry them.
func TestSSEEventDataJSONWriter_Write_ReportsConsumedBytesOnError(t *testing.T) {
	orig := MaxSSELineBytes
	MaxSSELineBytes = 5
	defer func() { MaxSSELineBytes = orig }()

	w := NewSSEEventDataJSONWriter(io.Discard, &dslmeta.Meta{}, nil, nil)
	// "ok\n" (3 bytes) fits and is consumed; "toolong\n" exceeds MaxSSELineBytes=5.
	n, err := w.Write([]byte("ok\ntoolong\n"))
	require.ErrorIs(t, err, ErrSSELineTooLong)
	require.Equal(t, 3, n) // "ok\n" was consumed before the error
}

// TestTransformSSEEventDataJSON_CRLFByteBudget documents the cross-path CRLF /
// LF byte-budget discrepancy. The transform strips \r before counting and does
// not charge blank lines. At budget=10 with "data: ab\r\n\r\n":
//
//   - Transform: "data: ab\r" stripped to "data: ab" (8 bytes) + 1 = 9 ≤ 10 → accepted.
//   - Relay: "data: ab\r\n" = 10; blank "\r\n" = 2; 10+2=12 > 10 → errSSEEventTooLarge.
//
// See TestSSEKeepAliveEventReader_CRLFByteBudget for the matching relay-side test.
func TestTransformSSEEventDataJSON_CRLFByteBudget(t *testing.T) {
	orig := MaxSSEEventBytes
	MaxSSEEventBytes = 10
	defer func() { MaxSSEEventBytes = orig }()

	// CRLF line "data: ab\r\n": stripped to "data: ab" (8 bytes) + 1 = 9 ≤ 10 → accepted.
	// Blank "\r\n": not charged. Event dispatched cleanly.
	in := "data: ab\r\n\r\n"
	ops := []JSONOp{{Op: "json_del", Path: "$.x"}}
	err := TransformSSEEventDataJSON(bytes.NewBufferString(in), io.Discard, &dslmeta.Meta{}, nil, ops)
	if err != nil {
		t.Errorf("CRLF event at budget 10: transform want nil (8+1=9 ≤ 10, blank not charged), got %v", err)
	}
}

// TestSSEEventDataJSONWriter_RejectsEventTooLarge verifies that Write returns
// ErrSSEEventTooLarge when the event accumulation would exceed MaxSSEEventBytes.
func TestSSEEventDataJSONWriter_RejectsEventTooLarge(t *testing.T) {
	orig := MaxSSEEventBytes
	MaxSSEEventBytes = 20
	defer func() { MaxSSEEventBytes = orig }()

	w := NewSSEEventDataJSONWriter(io.Discard, &dslmeta.Meta{}, nil, nil)
	// First line: 12 content bytes (+1 for \n = 13 total), fits
	_, err := w.Write([]byte(strings.Repeat("a", 12) + "\n"))
	require.NoError(t, err)
	// Second line: 10 content bytes (+1 for \n = 11 total), 13+11=24 > 20 — triggers event-level limit
	_, err = w.Write([]byte(strings.Repeat("b", 10) + "\n"))
	require.ErrorIs(t, err, ErrSSEEventTooLarge)
}

// TestTransformSSEEventDataJSON_RejectsTooManyLines verifies that addLine
// returns ErrSSETooManyLines once the per-event line count exceeds MaxSSELinesPerEvent.
func TestTransformSSEEventDataJSON_RejectsTooManyLines(t *testing.T) {
	orig := MaxSSELinesPerEvent
	MaxSSELinesPerEvent = 3
	defer func() { MaxSSELinesPerEvent = orig }()

	// 4 lines in one event (no blank line separator between them) exceeds limit of 3
	in := "data: x\ndata: x\ndata: x\ndata: x\n\n"
	ops := []JSONOp{{Op: "json_del", Path: "$.x"}}
	err := TransformSSEEventDataJSON(bytes.NewBufferString(in), io.Discard, &dslmeta.Meta{}, nil, ops)
	require.ErrorIs(t, err, ErrSSETooManyLines)
}

// TestSSEEventDataJSONWriter_RejectsTooManyLines verifies Write returns
// ErrSSETooManyLines once the per-event line count exceeds MaxSSELinesPerEvent.
func TestSSEEventDataJSONWriter_RejectsTooManyLines(t *testing.T) {
	orig := MaxSSELinesPerEvent
	MaxSSELinesPerEvent = 2
	defer func() { MaxSSELinesPerEvent = orig }()

	w := NewSSEEventDataJSONWriter(io.Discard, &dslmeta.Meta{}, nil, nil)
	_, err := w.Write([]byte("line1\nline2\nline3\n"))
	require.ErrorIs(t, err, ErrSSETooManyLines)
}

// errWriter is an io.Writer that always returns the given error.
type errWriter struct{ err error }

func (e *errWriter) Write(p []byte) (int, error) { return 0, e.err }

// failAfterNWriter succeeds for the first n Write calls, then returns err for all subsequent calls.
type failAfterNWriter struct {
	n   int
	err error
}

func (f *failAfterNWriter) Write(p []byte) (int, error) {
	if f.n <= 0 {
		return 0, f.err
	}
	f.n--
	return len(p), nil
}

// TestSSEEventDataJSONWriter_TerminatesAfterFinishError verifies that when Finish
// itself encounters an error (e.g. a downstream write failure during the final flush),
// the error is recorded as the terminal state: a second Finish call returns the same
// error without re-processing, and a Write call after the failed Finish also fails.
func TestSSEEventDataJSONWriter_TerminatesAfterFinishError(t *testing.T) {
	finishErr := errors.New("downstream closed during finish")
	// Allow zero successful writes so the first flush attempt in Finish fails.
	dst := &failAfterNWriter{n: 0, err: finishErr}

	w := NewSSEEventDataJSONWriter(dst, &dslmeta.Meta{}, nil, nil)
	// Write a data line without an event-boundary blank line; no flush fires during Write.
	_, err := w.Write([]byte("data: hello\n"))
	require.NoError(t, err)

	// Finish triggers ev.flush → dst.Write → error.
	firstFinishErr := w.Finish()
	require.ErrorIs(t, firstFinishErr, finishErr)

	// Second Finish must return the recorded error immediately without re-processing.
	require.ErrorIs(t, w.Finish(), finishErr)

	// Write after a failed Finish must also return the recorded error.
	_, writeErr := w.Write([]byte("data: more\n"))
	require.ErrorIs(t, writeErr, finishErr)
}

// TestSSEEventDataJSONWriter_TerminatesAfterFinishProcessLineError verifies that
// when Finish itself encounters a processLine error (not an ev.flush error), the
// error is recorded as the terminal state. It also asserts via downstream call count
// that no Write reaches dst after the error.
func TestSSEEventDataJSONWriter_TerminatesAfterFinishProcessLineError(t *testing.T) {
	orig := MaxSSELinesPerEvent
	MaxSSELinesPerEvent = 1
	defer func() { MaxSSELinesPerEvent = orig }()

	var cw countingWriter
	w := NewSSEEventDataJSONWriter(&cw, &dslmeta.Meta{}, nil, nil)

	// Write a complete data line; addLine accepts it (first line, at limit).
	// No flush fires here because there is no blank-line event boundary.
	_, err := w.Write([]byte("data: hello\n"))
	require.NoError(t, err)

	// Write a partial line (no \n) so it stays in w.partial.
	_, err = w.Write([]byte("data: world"))
	require.NoError(t, err)

	// No write to dst should have happened yet.
	require.Equal(t, 0, cw.calls)

	// Finish calls processLine for the buffered partial → addLine → ErrSSETooManyLines.
	firstFinishErr := w.Finish()
	require.ErrorIs(t, firstFinishErr, ErrSSETooManyLines)

	// The error occurred in processLine before any flush: dst must still be untouched.
	require.Equal(t, 0, cw.calls)

	// Subsequent Finish must return the recorded error without retrying.
	require.ErrorIs(t, w.Finish(), ErrSSETooManyLines)
	require.Equal(t, 0, cw.calls)

	// Write after a failed Finish must also return the recorded error without writing.
	_, writeErr := w.Write([]byte("data: more\n"))
	require.ErrorIs(t, writeErr, ErrSSETooManyLines)
	require.Equal(t, 0, cw.calls)
}

// TestSSEEventDataJSONWriter_TerminatesAfterAddLineError verifies that after
// processLine returns ErrSSETooManyLines (via addLine), all subsequent Write and
// Finish calls return the same error without processing any input.
func TestSSEEventDataJSONWriter_TerminatesAfterAddLineError(t *testing.T) {
	orig := MaxSSELinesPerEvent
	MaxSSELinesPerEvent = 2
	defer func() { MaxSSELinesPerEvent = orig }()

	w := NewSSEEventDataJSONWriter(io.Discard, &dslmeta.Meta{}, nil, nil)
	_, firstErr := w.Write([]byte("line1\nline2\nline3\n"))
	require.ErrorIs(t, firstErr, ErrSSETooManyLines)

	// Subsequent Write must return the recorded error without reading input.
	_, secondErr := w.Write([]byte("more\n"))
	require.ErrorIs(t, secondErr, ErrSSETooManyLines)

	// Finish must also return the recorded error.
	require.ErrorIs(t, w.Finish(), ErrSSETooManyLines)
}

// TestSSEEventDataJSONWriter_TerminatesAfterDownstreamWriteError verifies that
// after ev.flush returns a downstream write error, all subsequent Write and
// Finish calls return the same error without touching the (indeterminate) state.
func TestSSEEventDataJSONWriter_TerminatesAfterDownstreamWriteError(t *testing.T) {
	downstreamErr := errors.New("downstream closed")
	w := NewSSEEventDataJSONWriter(&errWriter{downstreamErr}, &dslmeta.Meta{}, nil, nil)

	// A complete event (data line + blank terminator) triggers ev.flush → dst.Write → error.
	_, firstErr := w.Write([]byte("data: hello\n\n"))
	require.ErrorIs(t, firstErr, downstreamErr)

	// Subsequent Write must return the recorded error.
	_, secondErr := w.Write([]byte("data: more\n"))
	require.ErrorIs(t, secondErr, downstreamErr)

	// Finish must also return the recorded error.
	require.ErrorIs(t, w.Finish(), downstreamErr)
}

// TestReadBoundedLine_MultiFragmentLine verifies that readBoundedLine correctly
// assembles a line that spans multiple bufio.Reader internal fragments (isPrefix=true).
func TestReadBoundedLine_MultiFragmentLine(t *testing.T) {
	orig := MaxSSELineBytes
	MaxSSELineBytes = 100
	defer func() { MaxSSELineBytes = orig }()

	// 50-byte line followed by another line; small bufio buffer forces ≥3 fragments.
	content := strings.Repeat("a", 50) + "\n" + "next\n"
	br := bufio.NewReaderSize(strings.NewReader(content), 20)

	line, err := readBoundedLine(br)
	require.NoError(t, err)
	require.Equal(t, strings.Repeat("a", 50), string(line))
}

// TestReadBoundedLine_AcceptsGeminiImageLine verifies that the observed Gemini
// image payload size is accepted by the shared SSE line budget.
func TestReadBoundedLine_AcceptsGeminiImageLine(t *testing.T) {
	const imageLineBytes = 4_227_072

	content := strings.Repeat("x", imageLineBytes) + "\n"
	br := bufio.NewReaderSize(strings.NewReader(content), 32*1024)

	line, err := readBoundedLine(br)
	require.NoError(t, err)
	require.Len(t, line, imageLineBytes)
}

// TestReadBoundedLine_RejectsLongLineAcrossFragments verifies that readBoundedLine
// returns ErrSSELineTooLong before accumulating the full over-limit line in memory,
// even when the line spans multiple bufio.Reader fragments.
func TestReadBoundedLine_RejectsLongLineAcrossFragments(t *testing.T) {
	orig := MaxSSELineBytes
	MaxSSELineBytes = 10
	defer func() { MaxSSELineBytes = orig }()

	// 100-byte line split into 5-byte fragments via small bufio buffer.
	content := strings.Repeat("x", 100) + "\n"
	br := bufio.NewReaderSize(strings.NewReader(content), 5)

	_, err := readBoundedLine(br)
	require.ErrorIs(t, err, ErrSSELineTooLong)
}

// errAfterLineReader delivers data bytes then returns err on every subsequent
// Read. Used to verify that underlying read errors are propagated by
// readBoundedLine.
type errAfterLineReader struct {
	data []byte
	err  error
	pos  int
}

func (r *errAfterLineReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, r.err
	}
	n := copy(p, r.data[r.pos:])
	r.pos += n
	if r.pos >= len(r.data) {
		return n, r.err
	}
	return n, nil
}

// TestReadBoundedLine_BoundaryCases covers edge cases not reachable through
// TransformSSEEventDataJSON (which uses a default 4096-byte bufio buffer).
// Note: bufio minimum buffer size is 16 bytes, so NewReaderSize(r, n) for n < 16
// silently uses 16; tests that need to force fragment boundaries must use bufSize=16
// (or larger) with inputs longer than the buffer.
func TestReadBoundedLine_BoundaryCases(t *testing.T) {
	t.Run("exactly_at_limit_accepted", func(t *testing.T) {
		orig := MaxSSELineBytes
		MaxSSELineBytes = 5
		defer func() { MaxSSELineBytes = orig }()
		br := bufio.NewReaderSize(strings.NewReader("hello\n"), 64)
		line, err := readBoundedLine(br)
		require.NoError(t, err)
		require.Equal(t, "hello", string(line))
	})

	t.Run("one_byte_over_limit_rejected", func(t *testing.T) {
		orig := MaxSSELineBytes
		MaxSSELineBytes = 5
		defer func() { MaxSSELineBytes = orig }()
		br := bufio.NewReaderSize(strings.NewReader("hello!\n"), 64)
		_, err := readBoundedLine(br)
		require.ErrorIs(t, err, ErrSSELineTooLong)
	})

	// ReadLine defers io.EOF: when the last bytes have no \n, it returns the
	// data with nil error; the subsequent call returns nil+io.EOF. This differs
	// from ReadSlice, which returns data+io.EOF together on the same call.
	t.Run("EOF_with_partial_line_exactly_at_limit", func(t *testing.T) {
		orig := MaxSSELineBytes
		MaxSSELineBytes = 5
		defer func() { MaxSSELineBytes = orig }()
		br := bufio.NewReaderSize(strings.NewReader("hello"), 64) // no \n
		line, err := readBoundedLine(br)
		require.NoError(t, err) // ReadLine defers EOF to the next call
		require.Equal(t, "hello", string(line))
		_, err = readBoundedLine(br)
		require.ErrorIs(t, err, io.EOF)
	})

	t.Run("EOF_with_partial_line_under_limit", func(t *testing.T) {
		br := bufio.NewReaderSize(strings.NewReader("hi"), 64)
		line, err := readBoundedLine(br)
		require.NoError(t, err) // ReadLine defers EOF to the next call
		require.Equal(t, "hi", string(line))
		_, err = readBoundedLine(br)
		require.ErrorIs(t, err, io.EOF)
	})

	t.Run("empty_input", func(t *testing.T) {
		br := bufio.NewReaderSize(strings.NewReader(""), 64)
		line, err := readBoundedLine(br)
		require.ErrorIs(t, err, io.EOF)
		require.Empty(t, line)
	})

	t.Run("CRLF_terminator_stripped", func(t *testing.T) {
		br := bufio.NewReaderSize(strings.NewReader("data: hello\r\n"), 64)
		line, err := readBoundedLine(br)
		require.NoError(t, err)
		require.Equal(t, "data: hello", string(line)) // ReadLine strips \r\n
	})

	// CRLF split across a bufio buffer boundary: 15 content bytes + '\r' fill the
	// 16-byte buffer. ReadLine unreads '\r' and returns (15 bytes, isPrefix=true).
	// The next call sees "\r\n" and strips both, returning "". Combined: 15 bytes.
	t.Run("CRLF_split_across_buffer_boundary", func(t *testing.T) {
		// bufSize=16 (minimum), 15 'a' bytes + "\r\n": '\r' fills byte 15 of the
		// buffer, ReadLine unreads it, so the first fragment is 15*'a' (isPrefix=true);
		// the second call reads "\r\n" and strips both, returning "".
		content := strings.Repeat("a", 15) + "\r\n"
		br := bufio.NewReaderSize(strings.NewReader(content), 16)
		line, err := readBoundedLine(br)
		require.NoError(t, err)
		require.Equal(t, strings.Repeat("a", 15), string(line))
	})

	// limit_exactly_at_fragment_boundary: total bytes equal limit across two fragments.
	t.Run("limit_exactly_at_fragment_boundary", func(t *testing.T) {
		orig := MaxSSELineBytes
		MaxSSELineBytes = 20
		defer func() { MaxSSELineBytes = orig }()
		// 16-byte buffer, 20-byte content: first fragment 16 bytes (isPrefix=true),
		// second fragment 4 bytes (isPrefix=false). 16+4=20 == limit → accepted.
		content := strings.Repeat("a", 20) + "\n"
		br := bufio.NewReaderSize(strings.NewReader(content), 16)
		line, err := readBoundedLine(br)
		require.NoError(t, err)
		require.Equal(t, strings.Repeat("a", 20), string(line))
	})

	// limit_one_byte_over_at_fragment_boundary: first fragment fits, second pushes total over limit.
	t.Run("limit_one_byte_over_at_fragment_boundary", func(t *testing.T) {
		orig := MaxSSELineBytes
		MaxSSELineBytes = 20
		defer func() { MaxSSELineBytes = orig }()
		// 16-byte buffer, 21-byte content: first fragment 16 bytes (≤20, OK);
		// second fragment 5 bytes pushes 16+5=21 > 20 → ErrSSELineTooLong.
		content := strings.Repeat("a", 21) + "\n"
		br := bufio.NewReaderSize(strings.NewReader(content), 16)
		_, err := readBoundedLine(br)
		require.ErrorIs(t, err, ErrSSELineTooLong)
	})

	// EOF_across_fragment_boundary: unterminated line spanning two fragments.
	// ReadLine defers EOF from the second fragment to the next call.
	t.Run("EOF_across_fragment_boundary", func(t *testing.T) {
		// 16-byte buffer, 20-byte input (no \n): first fragment 16 bytes (isPrefix=true),
		// second fragment 4 bytes with deferred EOF. Second readBoundedLine call returns EOF.
		content := strings.Repeat("a", 20) // no \n
		br := bufio.NewReaderSize(strings.NewReader(content), 16)
		line, err := readBoundedLine(br)
		require.NoError(t, err) // ReadLine defers EOF from second fragment
		require.Equal(t, strings.Repeat("a", 20), string(line))
		_, err = readBoundedLine(br)
		require.ErrorIs(t, err, io.EOF)
	})

	// ReadLine swallows the error on the call that returns data, deferring it
	// to the next call. The first call returns data+nil; the subsequent call
	// returns nil+error.
	t.Run("read_error_propagated", func(t *testing.T) {
		readErr := errors.New("upstream error")
		src := &errAfterLineReader{data: []byte("partial"), err: readErr}
		br := bufio.NewReaderSize(src, 64)
		got, err := readBoundedLine(br)
		require.NoError(t, err) // ReadLine defers the error to the next call
		require.Equal(t, "partial", string(got))
		_, err = readBoundedLine(br)
		require.ErrorIs(t, err, readErr)
	})

	// read_error_across_fragment_boundary: error arrives after the first fragment.
	// ReadLine defers it from the second fragment to the next call.
	t.Run("read_error_across_fragment_boundary", func(t *testing.T) {
		readErr := errors.New("network error")
		// 16-byte buffer: first read delivers 16 bytes (nil), second delivers 4 bytes
		// + readErr. ReadLine defers readErr; second readBoundedLine call returns it.
		src := &errAfterLineReader{data: []byte(strings.Repeat("a", 20)), err: readErr}
		br := bufio.NewReaderSize(src, 16)
		line, err := readBoundedLine(br)
		require.NoError(t, err) // ReadLine defers error from second fragment
		require.Equal(t, strings.Repeat("a", 20), string(line))
		_, err = readBoundedLine(br)
		require.ErrorIs(t, err, readErr)
	})
}

// --- readBoundedLine benchmarks ---

// readBoundedLineFragments is the collect-then-join alternative (commit
// a0d22ef) kept here for comparison benchmarks. Despite the single final join,
// benchmarks show it is slower and allocates more than the append approach: on
// the common path (single fragment) it adds one extra [][]byte allocation, and
// on the multi-fragment path each fragment becomes a separate heap object
// before the join allocates the final buffer — roughly 2.5× more allocations
// overall.
func readBoundedLineFragments(br *bufio.Reader) ([]byte, error) { //nolint:unparam
	var fragments [][]byte
	total := 0
	for {
		fragment, isPrefix, err := br.ReadLine()
		total += len(fragment)
		if total > MaxSSELineBytes {
			return nil, ErrSSELineTooLong
		}
		if isPrefix {
			cp := make([]byte, len(fragment))
			copy(cp, fragment)
			fragments = append(fragments, cp)
			if err != nil {
				return bytes.Join(fragments, nil), err
			}
			continue
		}
		if len(fragment) > 0 {
			fragments = append(fragments, fragment)
		}
		return bytes.Join(fragments, nil), err
	}
}

// BenchmarkReadBoundedLine_Short measures the common hot path: a 22-byte
// content line that fits in one ReadLine call (isPrefix=false).
//
//	go test ./pkg/dslconfig/ -run='^$' -bench=BenchmarkReadBoundedLine -benchmem
func BenchmarkReadBoundedLine_Short(b *testing.B) {
	raw := []byte("data: {\"delta\":\"hello\"}\n") // 23 bytes in; 22 bytes out
	rd := bufio.NewReaderSize(bytes.NewReader(nil), 4096)
	b.SetBytes(int64(len(raw) - 1))
	b.ReportAllocs()
	for b.Loop() {
		rd.Reset(bytes.NewReader(raw))
		_, _ = readBoundedLine(rd)
	}
}

// BenchmarkReadBoundedLineFragments_Short is the same workload against the
// collect-then-join alternative. Compare with BenchmarkReadBoundedLine_Short.
func BenchmarkReadBoundedLineFragments_Short(b *testing.B) {
	raw := []byte("data: {\"delta\":\"hello\"}\n")
	rd := bufio.NewReaderSize(bytes.NewReader(nil), 4096)
	b.SetBytes(int64(len(raw) - 1))
	b.ReportAllocs()
	for b.Loop() {
		rd.Reset(bytes.NewReader(raw))
		_, _ = readBoundedLineFragments(rd)
	}
}

// BenchmarkReadBoundedLine_MultiFragment measures the multi-fragment path:
// a 1 MiB content line through a 4096-byte bufio buffer, forcing ~256 ReadLine
// calls with isPrefix=true and exercising append's amortised growth at scale.
func BenchmarkReadBoundedLine_MultiFragment(b *testing.B) {
	raw := []byte(strings.Repeat("x", 1*1024*1024) + "\n") // ~256 × 4096-byte fragments
	rd := bufio.NewReaderSize(bytes.NewReader(nil), 4096)
	b.SetBytes(int64(len(raw) - 1))
	b.ReportAllocs()
	for b.Loop() {
		rd.Reset(bytes.NewReader(raw))
		_, _ = readBoundedLine(rd)
	}
}

// BenchmarkReadBoundedLineFragments_MultiFragment is the same multi-fragment
// workload against the collect-then-join alternative.
func BenchmarkReadBoundedLineFragments_MultiFragment(b *testing.B) {
	raw := []byte(strings.Repeat("x", 1*1024*1024) + "\n")
	rd := bufio.NewReaderSize(bytes.NewReader(nil), 4096)
	b.SetBytes(int64(len(raw) - 1))
	b.ReportAllocs()
	for b.Loop() {
		rd.Reset(bytes.NewReader(raw))
		_, _ = readBoundedLineFragments(rd)
	}
}

func responseJSONPayloads(t *testing.T, raw []byte) []map[string]any {
	t.Helper()
	var payloads []map[string]any
	for _, ev := range bytes.Split(raw, []byte("\n\n")) {
		for _, line := range bytes.Split(ev, []byte("\n")) {
			line = bytes.TrimSpace(line)
			if !bytes.HasPrefix(line, []byte("data:")) {
				continue
			}
			body := bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
			if len(body) == 0 || bytes.Equal(body, []byte("[DONE]")) {
				continue
			}
			var obj map[string]any
			require.NoError(t, json.Unmarshal(body, &obj))
			payloads = append(payloads, obj)
		}
	}
	return payloads
}
