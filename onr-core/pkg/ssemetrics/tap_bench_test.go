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

// --- pre-optimization helpers (inline []byte literals on every call) ---

func processLineBytesOld(t *Tap, line []byte) {
	if len(line) == 0 {
		flushOld(t)
		return
	}
	field, value, ok := bytes.Cut(line, []byte(":"))
	if !ok {
		return
	}
	value = bytes.TrimSpace(value)
	if bytes.Equal(field, []byte("data")) {
		t.curData = append(t.curData, append([]byte(nil), value...))
	} else if bytes.Equal(field, []byte("event")) {
		t.curEvent = string(value)
	}
}

func flushOld(t *Tap) {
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

// writeOld replicates Tap.Write + Finish using the old inline-alloc helpers.
func writeOld(tap *Tap, stream []byte) {
	p := stream
	for len(p) > 0 {
		idx := bytes.IndexByte(p, '\n')
		if idx < 0 {
			tap.lineBuf = append(tap.lineBuf, p...)
			break
		}
		tap.lineBuf = append(tap.lineBuf, p[:idx]...)
		processLineBytesOld(tap, bytes.TrimRight(tap.lineBuf, "\r"))
		tap.lineBuf = tap.lineBuf[:0]
		p = p[idx+1:]
	}
	if len(tap.lineBuf) > 0 {
		processLineBytesOld(tap, bytes.TrimRight(tap.lineBuf, "\r"))
		tap.lineBuf = tap.lineBuf[:0]
	}
	flushOld(tap)
}

// --- micro-benchmarks: per-line processLineBytes ---

// BenchmarkProcessLine_PackageVars benchmarks processLineBytes with package-level
// []byte vars (current implementation — no per-call allocations for field tokens).
func BenchmarkProcessLine_PackageVars(b *testing.B) {
	tap := &Tap{eventDataHandler: &noopEventHandler{}}
	line := []byte(`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tap.processLineBytes(line)
		tap.curData = tap.curData[:0]
	}
}

// BenchmarkProcessLine_InlineAllocs benchmarks processLineBytes with inline
// []byte literals (pre-optimization — allocates separator and field tokens on
// every call).
func BenchmarkProcessLine_InlineAllocs(b *testing.B) {
	tap := &Tap{eventDataHandler: &noopEventHandler{}}
	line := []byte(`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}`)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		processLineBytesOld(tap, line)
		tap.curData = tap.curData[:0]
	}
}

// --- stream-level benchmarks: full Write + Finish on 50 events ---

// BenchmarkTapWrite_PackageVars benchmarks the current implementation across a
// realistic 50-event SSE stream.
func BenchmarkTapWrite_PackageVars(b *testing.B) {
	stream := buildBenchStream(50)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tap := NewTap(WithEventDataHandler(&noopEventHandler{}))
		_, _ = tap.Write(stream)
		tap.Finish()
	}
}

// BenchmarkTapWrite_InlineAllocs benchmarks the pre-optimization path on the
// same 50-event stream.
func BenchmarkTapWrite_InlineAllocs(b *testing.B) {
	stream := buildBenchStream(50)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tap := &Tap{eventDataHandler: &noopEventHandler{}}
		writeOld(tap, stream)
	}
}
