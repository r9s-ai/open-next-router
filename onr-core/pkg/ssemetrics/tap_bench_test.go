package ssemetrics

import (
	"bytes"
	"strings"
	"testing"
)

type noopEventHandler struct{}

func (h *noopEventHandler) OnSSEEventDataJSON(string, []byte) error { return nil }

// buildBenchStream returns a realistic SSE stream with n text-delta events
// followed by a [DONE] sentinel.
func buildBenchStream(n int) []byte {
	var buf strings.Builder
	for i := 0; i < n; i++ {
		buf.WriteString("event: content_block_delta\n")
		buf.WriteString(`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hello world"}}`)
		buf.WriteString("\n\n")
	}
	buf.WriteString("event: message_stop\n")
	buf.WriteString("data: [DONE]\n\n")
	return []byte(buf.String())
}

// --- base algorithm helpers ---
//
// These replicate the exact base (main-branch) implementation:
//   - Write: byte-by-byte range loop (not bytes.IndexByte)
//   - processLineBytes: bytes.HasPrefix + bytes.TrimPrefix switch (not bytes.Cut)
//   - flush: inline []byte literals (not package-level vars)
//   - NewTap: returned nil when no handlers; construct tap directly in benchmarks

func processLineBytesBase(t *Tap, line []byte) {
	switch {
	case len(bytes.TrimSpace(line)) == 0:
		flushBase(t)
	case bytes.HasPrefix(line, []byte("event:")):
		t.curEvent = string(bytes.TrimSpace(bytes.TrimPrefix(line, []byte("event:"))))
	case bytes.HasPrefix(line, []byte("data:")):
		payload := bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
		t.curData = append(t.curData, append([]byte(nil), payload...))
	}
}

func flushBase(t *Tap) {
	if len(t.curData) == 0 {
		t.curEvent = ""
		return
	}
	payload := bytes.TrimSpace(bytes.Join(t.curData, []byte{'\n'}))
	t.curData = t.curData[:0]
	if len(payload) == 0 || bytes.Equal(payload, []byte("[DONE]")) {
		t.curEvent = ""
		return
	}
	if t.dataHandler != nil {
		_ = t.dataHandler.OnSSEDataJSON(payload)
	}
	if t.eventDataHandler != nil {
		_ = t.eventDataHandler.OnSSEEventDataJSON(t.curEvent, payload)
	}
	t.curEvent = ""
}

// writeBase replicates the base Write + Finish: byte-by-byte loop, HasPrefix
// field parsing, inline []byte literals.
func writeBase(tap *Tap, stream []byte) {
	for _, b := range stream {
		if b == '\n' {
			processLineBytesBase(tap, bytes.TrimRight(tap.lineBuf, "\r"))
			tap.lineBuf = tap.lineBuf[:0]
			continue
		}
		tap.lineBuf = append(tap.lineBuf, b)
	}
	if len(tap.lineBuf) > 0 {
		processLineBytesBase(tap, bytes.TrimRight(tap.lineBuf, "\r"))
		tap.lineBuf = tap.lineBuf[:0]
	}
	flushBase(tap)
}

// --- micro-benchmarks: per-line processLineBytes ---

// BenchmarkProcessLine_PR benchmarks the PR processLineBytes: bytes.Cut +
// package-level []byte vars for field tokens.
func BenchmarkProcessLine_PR(b *testing.B) {
	tap := &Tap{eventDataHandler: &noopEventHandler{}}
	line := []byte(`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tap.processLineBytes(line)
		tap.curData = tap.curData[:0]
	}
}

// BenchmarkProcessLine_Base benchmarks the base processLineBytes: bytes.HasPrefix
// + bytes.TrimPrefix switch with inline []byte literals.
func BenchmarkProcessLine_Base(b *testing.B) {
	tap := &Tap{eventDataHandler: &noopEventHandler{}}
	line := []byte(`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		processLineBytesBase(tap, line)
		tap.curData = tap.curData[:0]
	}
}

// --- stream-level benchmarks: full Write + Finish on 50 events ---

// BenchmarkTapWrite_PR benchmarks the PR Write path: bytes.IndexByte line
// scanning + bytes.Cut field parsing + package-level []byte vars.
func BenchmarkTapWrite_PR(b *testing.B) {
	stream := buildBenchStream(50)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tap := NewTap(WithEventDataHandler(&noopEventHandler{}))
		_, _ = tap.Write(stream)
		tap.Finish()
	}
}

// BenchmarkTapWrite_Base benchmarks the base Write path: byte-by-byte loop +
// HasPrefix field parsing + inline []byte literals. The base NewTap returned nil
// when no handlers were registered; the tap is constructed directly here to
// match the allocation profile of the base non-nil tap path.
func BenchmarkTapWrite_Base(b *testing.B) {
	stream := buildBenchStream(50)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tap := &Tap{eventDataHandler: &noopEventHandler{}}
		writeBase(tap, stream)
	}
}
