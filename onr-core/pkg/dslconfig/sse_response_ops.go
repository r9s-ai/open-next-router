package dslconfig

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"

	"github.com/r9s-ai/open-next-router/onr-core/pkg/dslmeta"
)

// ErrSSELineTooLong is returned when a single SSE line (content before \n)
// exceeds MaxSSELineBytes. It bounds partial-line accumulation in
// SSEEventDataJSONWriter.Write and the ReadBytes buffer in
// TransformSSEEventDataJSON.
var ErrSSELineTooLong = errors.New("sse: line exceeds maximum byte length")

// ErrSSEEventTooLarge is returned when the total byte length of all lines
// accumulated in one SSE event by sseEventBuf.addLine exceeds MaxSSEEventBytes.
var ErrSSEEventTooLarge = errors.New("sse: event exceeds maximum byte length")

// ErrSSETooManyLines is returned when the number of non-empty lines in one SSE
// event exceeds MaxSSELinesPerEvent. It bounds per-line slice-header overhead
// that the byte counter in addLine does not capture.
var ErrSSETooManyLines = errors.New("sse: event exceeds maximum line count")

// MaxSSELineBytes is the maximum byte length of a single SSE line (without \n).
// Shared with relay/internal/transport as the per-line read budget.
//
// Declared as var rather than const so tests can lower the limit without
// allocating multi-MiB input buffers. The alternative — extracting limits into
// a parameter struct passed through every caller — is the right long-term
// design but requires a larger refactor. Until then, treat this as immutable:
// must not be modified after program initialization. These vars are read
// concurrently by every active SSE stream goroutine without synchronization;
// modifying them at runtime causes a data race. Test-only overrides must be
// set before any goroutine that reads SSE begins.
// Gemini image responses may place a base64-encoded image in one data line.
// Keep this at the event budget so a valid single-line image event is not
// rejected before MaxSSEEventBytes can enforce the total event bound.
var MaxSSELineBytes = 10 * 1024 * 1024 // 10 MiB

// MaxSSEEventBytes is the maximum total byte length of all lines in one SSE
// event as tracked by sseEventBuf.addLine.
// Shared with relay/internal/transport as the total buffer budget.
//
// Declared as var rather than const for the same reason as MaxSSELineBytes.
// Must not be modified after program initialization; see MaxSSELineBytes.
// The event budget leaves room for a large data line plus SSE framing and
// additional fields while keeping per-event accumulation bounded.
var MaxSSEEventBytes = 20 * 1024 * 1024 // 20 MiB

// MaxSSELinesPerEvent is the maximum number of non-empty lines in one SSE event.
// It caps per-line slice-header overhead (24 bytes each) independently of the
// byte counter: at the 20 MiB byte limit with 1-byte lines, without this cap,
// addLine would allow ~20 million lines before firing, producing ~480 MiB of
// slice-header overhead alone.
// Shared with relay/internal/transport as the per-event line count budget.
//
// Declared as var rather than const for the same reason as MaxSSELineBytes.
// Must not be modified after program initialization; see MaxSSELineBytes.
var MaxSSELinesPerEvent = 1000

// sseEventBuf accumulates the lines of one SSE event between field lines and
// the blank-line terminator. rawLines holds every non-empty line verbatim;
// dataParts holds the trimmed payload of each "data:" line; metaLines holds
// all non-data field lines (event:, id:, retry:, comments).
//
// Memory model: addLine copies each line into the struct so the caller's read
// buffer can be reused immediately (primary copy, lives until reset()).
// writeRaw and writeNormalizedJSON assemble a bytes.Buffer from these copies
// to do a single w.Write call (secondary copy, transient — freed after Write
// returns). The JSON transform path additionally allocates for json.Unmarshal
// (parsed object) and json.Marshal (output bytes). Peak memory per in-flight
// event is roughly 2× raw event size for passthrough events, and up to ~5×
// for large JSON transform events.
//
// Two independent unbounded-accumulation paths are both bounded by size caps:
//
//  1. Partial-line path: SSEEventDataJSONWriter.Write checks w.partial.Len()+
//     pending bytes against MaxSSELineBytes before accumulating; TransformSSEEventDataJSON
//     uses readBoundedLine which calls ReadLine in a loop and checks cumulative
//     fragment length against MaxSSELineBytes before each append, so the check
//     fires during accumulation rather than after the full line is in memory.
//     Either path returns ErrSSELineTooLong when exceeded.
//
//  2. Event-level path: addLine tracks totalBytes across all lines in the current
//     event and returns ErrSSEEventTooLarge when the cumulative length would exceed
//     MaxSSEEventBytes. The byte counter is an approximate memory budget: each line
//     also allocates a 24-byte slice header, so a pathological many-short-line event
//     can produce slice-header overhead well beyond the byte count. addLine therefore
//     also checks len(rawLines) against MaxSSELinesPerEvent and returns
//     ErrSSETooManyLines when exceeded, independently bounding that overhead.
type sseEventBuf struct {
	rawLines   [][]byte
	dataParts  [][]byte
	metaLines  [][]byte
	totalBytes int
}

func (b *sseEventBuf) reset() {
	// Set to nil rather than [:0] so the GC can reclaim both the backing arrays
	// and the per-line []byte copies they reference. Keeping capacity would save
	// a tiny allocation (a few dozen bytes for 2–5 slice headers) but at the
	// cost of retaining references to previous event data for the stream lifetime.
	b.rawLines = nil
	b.dataParts = nil
	b.metaLines = nil
	b.totalBytes = 0
}

func (b *sseEventBuf) isEmpty() bool {
	return len(b.rawLines) == 0 && len(b.dataParts) == 0 && len(b.metaLines) == 0
}

// addLine appends line to the event buffer. It returns ErrSSEEventTooLarge if
// the cumulative byte length of all lines in the current event would exceed
// MaxSSEEventBytes, and ErrSSETooManyLines if the number of lines would exceed
// MaxSSELinesPerEvent. line must be a complete SSE field line with the trailing
// \n (and any \r) already stripped.
//
// The byte budget counts len(line)+1 per line to include the stripped \n
// terminator. Blank lines (len(line)==0) are skipped without charging.
// This diverges from relay's readLoopEvents in two ways: (1) relay charges
// 1-2 bytes for the blank terminator; this path charges 0. (2) for CRLF
// content lines relay charges content+2; this path charges content+1 after
// stripping \r. Near the per-event limit the two paths may treat the same
// event differently; see TestTransformSSEEventDataJSON_CRLFByteBudget.
// b must not be nil.
func (b *sseEventBuf) addLine(line []byte) error {
	if len(line) == 0 {
		return nil
	}
	if len(b.rawLines) >= MaxSSELinesPerEvent {
		return ErrSSETooManyLines
	}
	if b.totalBytes+len(line)+1 > MaxSSEEventBytes {
		return ErrSSEEventTooLarge
	}
	b.totalBytes += len(line) + 1
	b.rawLines = append(b.rawLines, append([]byte(nil), line...))
	if bytes.HasPrefix(line, []byte("data:")) {
		rest := bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
		b.dataParts = append(b.dataParts, append([]byte(nil), rest...))
		return nil
	}
	b.metaLines = append(b.metaLines, append([]byte(nil), line...))
	return nil
}

func (b *sseEventBuf) payload() []byte {
	return bytes.TrimSpace(bytes.Join(b.dataParts, []byte{'\n'}))
}

func (b *sseEventBuf) eventName() string {
	for _, line := range b.metaLines {
		if bytes.HasPrefix(line, []byte("event:")) {
			return string(bytes.TrimSpace(bytes.TrimPrefix(line, []byte("event:"))))
		}
	}
	return ""
}

// writeRaw emits the buffered event unchanged as a single w.Write call.
// All lines are assembled into one bytes.Buffer first because w is typically
// a flush-on-write wrapper (e.g. flushWriter in the relay); a single Write
// means a single Flush per event, which is the invariant this package
// establishes. The bytes.Buffer is the secondary copy described in sseEventBuf
// and is freed immediately after Write returns.
//
// Two alternatives that do not work here:
//   - sync.Pool for buf: a large event causes the pool to retain a large
//     buffer until the next GC cycle, amplifying peak RSS under concurrency.
//   - Chunked writes (flush buf to w mid-event): still multiple w.Write calls,
//     so still multiple Flush calls per event — the problem we are solving.
//
// b must not be nil.
func (b *sseEventBuf) writeRaw(w io.Writer) error {
	var buf bytes.Buffer
	for _, l := range b.rawLines {
		buf.Write(l)
		buf.WriteByte('\n')
	}
	buf.WriteByte('\n')
	_, err := w.Write(buf.Bytes())
	return err
}

// writeNormalizedJSON emits the transformed event as a single w.Write call.
// metaLines (event:, id:, etc.) are prepended to the already-marshalled
// jsonBytes and written together so that w sees exactly one Write per event.
// The bytes.Buffer is the secondary copy described in sseEventBuf and is freed
// immediately after Write returns. See writeRaw for the rationale on why
// pooling and chunked writes are not viable here.
// b must not be nil.
func (b *sseEventBuf) writeNormalizedJSON(w io.Writer, jsonBytes []byte) error {
	var buf bytes.Buffer
	for _, l := range b.metaLines {
		buf.Write(l)
		buf.WriteByte('\n')
	}
	buf.WriteString("data: ")
	buf.Write(jsonBytes)
	buf.WriteString("\n\n")
	_, err := w.Write(buf.Bytes())
	return err
}

func (b *sseEventBuf) flush(w io.Writer, meta *dslmeta.Meta, rules []SSEJSONDelIfRule, ops []JSONOp, counts []int) error {
	if b.isEmpty() {
		return nil
	}
	event := b.eventName()
	// Keep multi-line data on the existing path to preserve its output format.
	// Skip JSON decoding only when no rule can inspect or change this event.
	if len(rules) == 0 && len(ops) > 0 && len(b.dataParts) == 1 {
		allSkipped := true
		for i, op := range ops {
			if !shouldSkipJSONOp(event, op, counts, i) {
				allSkipped = false
				break
			}
		}
		if allSkipped {
			return b.writeRaw(w)
		}
	}
	payload := b.payload()
	if len(payload) == 0 || bytes.Equal(payload, []byte("[DONE]")) {
		return b.writeRaw(w)
	}

	obj, ok := parseJSONObject(payload)
	if !ok {
		return b.writeRaw(w)
	}

	applySSEJSONDelIf(obj, rules)
	if err := applyJSONOpsToObject(meta, obj, ops, event, counts); err != nil {
		return err
	}
	outJSON, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	return b.writeNormalizedJSON(w, outJSON)
}

func parseJSONObject(payload []byte) (map[string]any, bool) {
	var obj map[string]any
	if err := json.Unmarshal(payload, &obj); err != nil || obj == nil {
		return nil, false
	}
	return obj, true
}

// SSEEventDataJSONWriter is an [io.Writer] that applies [SSEJSONDelIfRule] and [JSONOp]
// rules to each complete SSE event's data payload before forwarding to an inner writer.
// It buffers incomplete lines across Write calls. Callers must invoke Finish after the
// last Write to flush any trailing buffered state.
//
// The per-line and per-event size checks inside Write are write-side protection and
// remain necessary even when the upstream reader enforces its own per-line limit (e.g.
// readBoundedSSELine). The reader bound applies to what the transform reads from
// upstream; this writer receives what the transform emits after protocol conversion,
// which may differ in structure. Crucially, no reader-side check covers per-event
// byte or line accumulation across multiple Write calls — that is exclusively guarded
// by sseEventBuf.addLine inside this writer.
//
// Once Write or Finish returns a non-nil error the writer is permanently terminated: all
// subsequent Write and Finish calls return the same error immediately without processing
// any input. Internal state after an error is indeterminate; callers must not retry or
// reuse the writer.
type SSEEventDataJSONWriter struct {
	dst      io.Writer
	meta     *dslmeta.Meta
	rules    []SSEJSONDelIfRule
	ops      []JSONOp
	counts   []int
	ev       sseEventBuf
	partial  bytes.Buffer
	writeErr error // first error from Write; set once, never cleared
}

// NewSSEEventDataJSONWriter returns an [SSEEventDataJSONWriter] that transforms each SSE
// event's JSON data payload inline and forwards the result to dst.
func NewSSEEventDataJSONWriter(dst io.Writer, meta *dslmeta.Meta, rules []SSEJSONDelIfRule, ops []JSONOp) *SSEEventDataJSONWriter {
	return &SSEEventDataJSONWriter{
		dst:    dst,
		meta:   meta,
		rules:  rules,
		ops:    ops,
		counts: make([]int, len(ops)),
	}
}

// Write implements [io.Writer]. It buffers bytes until complete SSE lines are
// available, then applies the configured rules and ops to each complete event.
// It returns ErrSSELineTooLong if any single line (content before \n) would
// exceed MaxSSELineBytes, ErrSSEEventTooLarge if the accumulated byte length of
// one event's lines would exceed MaxSSEEventBytes, and ErrSSETooManyLines if
// the number of lines in one event would exceed MaxSSELinesPerEvent.
// On error, n reflects the number of bytes consumed before the error so the
// caller can determine which bytes have already been processed.
// Once an error is returned the writer is permanently terminated; all subsequent
// Write and Finish calls return the same error.
// w must not be nil.
func (w *SSEEventDataJSONWriter) Write(p []byte) (int, error) {
	if w.writeErr != nil {
		return 0, w.writeErr
	}
	consumed := 0
	for len(p) > 0 {
		idx := bytes.IndexByte(p, '\n')
		if idx < 0 {
			// No \n in p: bytes will accumulate in w.partial until the next Write.
			// addLine is never called for a line without \n, so this is the only
			// guard against unbounded partial-line growth. addLine's event-total
			// check (MaxSSEEventBytes = 20 MiB) would not fire here.
			if w.partial.Len()+len(p) > MaxSSELineBytes {
				w.writeErr = ErrSSELineTooLong
				return consumed, ErrSSELineTooLong
			}
			w.partial.Write(p)
			consumed += len(p)
			break
		}
		// \n found: w.partial + p[:idx] is the full assembled line. addLine will
		// check the cumulative event total (MaxSSEEventBytes = 20 MiB), but that
		// is a weaker per-line bound than MaxSSELineBytes (10 MiB). Check here
		// before writing to w.partial so the per-line limit is enforced uniformly
		// regardless of whether the line spans multiple Write calls.
		if w.partial.Len()+idx > MaxSSELineBytes {
			w.writeErr = ErrSSELineTooLong
			return consumed, ErrSSELineTooLong
		}
		w.partial.Write(p[:idx])
		p = p[idx+1:]
		consumed += idx + 1
		if err := w.processLine(); err != nil {
			w.writeErr = err
			return consumed, err
		}
	}
	return consumed, nil
}

func (w *SSEEventDataJSONWriter) processLine() error {
	trimmed := bytes.TrimRight(w.partial.Bytes(), "\r")
	if len(bytes.TrimSpace(trimmed)) == 0 {
		w.partial.Reset()
		if err := w.ev.flush(w.dst, w.meta, w.rules, w.ops, w.counts); err != nil {
			return err
		}
		w.ev.reset()
	} else {
		if err := w.ev.addLine(trimmed); err != nil { // addLine copies trimmed before we reset
			return err
		}
		w.partial.Reset()
	}
	return nil
}

// Finish flushes any buffered trailing content. Must be called after the last Write.
// If Write previously returned a non-nil error, Finish returns the same error immediately.
// If Finish itself encounters an error, that error is recorded as the terminal error so
// that any subsequent Write or Finish call returns it without re-processing.
func (w *SSEEventDataJSONWriter) Finish() error {
	if w.writeErr != nil {
		return w.writeErr
	}
	if w.partial.Len() > 0 {
		if err := w.processLine(); err != nil {
			w.writeErr = err
			return err
		}
	}
	if !w.ev.isEmpty() {
		if err := w.ev.flush(w.dst, w.meta, w.rules, w.ops, w.counts); err != nil {
			w.writeErr = err
			return err
		}
		w.ev.reset()
	}
	return nil
}

// readBoundedLine reads one complete SSE line from br without the trailing
// newline. It accumulates fragments via ReadLine (each at most
// bufio.Reader.Size() bytes) and checks cumulative length against
// MaxSSELineBytes before each append. It returns ErrSSELineTooLong as soon
// as that check fires, without reading further. At EOF with no pending bytes
// it returns nil, io.EOF.
//
// Implementation note — append vs collect-then-join:
// append(line, fragment...) copies each fragment immediately into the growing
// result slice. For the common path (line fits in one bufio fill), this is a
// single allocation and a single copy. A "collect fragments into [][]byte then
// bytes.Join" approach adds one extra allocation per call on the common path
// and roughly 2.5× more allocations on the multi-fragment path, because each
// fragment copy becomes a separate heap object before the join allocates the
// final buffer. The append growth strategy amortises reallocation better across
// the range of line sizes seen in practice.
func readBoundedLine(br *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		fragment, isPrefix, err := br.ReadLine()
		if len(line)+len(fragment) > MaxSSELineBytes {
			return nil, ErrSSELineTooLong
		}
		// append copies fragment into line before the next ReadLine call
		// overwrites the reader's internal buffer.
		line = append(line, fragment...)
		if !isPrefix {
			return line, err
		}
		if err != nil {
			return line, err
		}
	}
}

// TransformSSEEventDataJSON applies response SSE rules to a text/event-stream.
//
// It reads from r and writes to w, event-by-event, using the SSE framing rules:
// lines are grouped until a blank line; each "data:" line contributes a payload line.
//
// For each event:
//   - If joined data payload is "[DONE]" or empty: event is passed through unchanged.
//   - If no rule can apply to a single-data-line event: pass it through without decoding JSON.
//   - If payload is a JSON object: apply SSEJSONDelIf (in order), then JSONOps (in order),
//     and emit a normalized event (all original non-data lines preserved, data re-emitted as a single JSON line).
//   - Otherwise: event is passed through unchanged.
func TransformSSEEventDataJSON(r io.Reader, w io.Writer, meta *dslmeta.Meta, rules []SSEJSONDelIfRule, ops []JSONOp) error {
	if len(rules) == 0 && len(ops) == 0 {
		_, err := io.Copy(w, r)
		return err
	}

	br := bufio.NewReader(r)
	var ev sseEventBuf
	counts := make([]int, len(ops))

	for {
		line, err := readBoundedLine(br)
		if err != nil && err != io.EOF {
			return err
		}

		if len(bytes.TrimSpace(line)) == 0 {
			if err2 := ev.flush(w, meta, rules, ops, counts); err2 != nil {
				return err2
			}
			ev.reset()
		} else {
			if err2 := ev.addLine(line); err2 != nil {
				return err2
			}
		}

		if err == io.EOF {
			if !ev.isEmpty() {
				if err2 := ev.flush(w, meta, rules, ops, counts); err2 != nil {
					return err2
				}
			}
			return nil
		}
	}
}

func applySSEJSONDelIf(obj map[string]any, rules []SSEJSONDelIfRule) {
	if obj == nil || len(rules) == 0 {
		return
	}
	for _, r := range rules {
		v, ok := jsonGet(obj, r.CondPath)
		if !ok {
			continue
		}
		s, ok := v.(string)
		if !ok {
			continue
		}
		if s != r.Equals {
			continue
		}
		_, _ = jsonDel(obj, r.DelPath)
	}
}

func jsonGet(root map[string]any, path string) (any, bool) {
	parts, err := parseObjectPath(path)
	if err != nil || len(parts) == 0 {
		return nil, false
	}
	cur := root
	for i := 0; i < len(parts)-1; i++ {
		next, ok := cur[parts[i]]
		if !ok {
			return nil, false
		}
		m, ok := next.(map[string]any)
		if !ok || m == nil {
			return nil, false
		}
		cur = m
	}
	v, ok := cur[parts[len(parts)-1]]
	return v, ok
}

func applyJSONOpsToObject(meta *dslmeta.Meta, obj map[string]any, ops []JSONOp, event string, counts []int) error {
	if obj == nil || len(ops) == 0 {
		return nil
	}
	for i, op := range ops {
		if shouldSkipJSONOp(event, op, counts, i) {
			continue
		}
		changed := false
		switch op.Op {
		case jsonOpSet:
			val, err := evalJSONValueExpr(meta, op.ValueExpr)
			if err != nil {
				return err
			}
			opChanged, err := jsonSet(obj, op.Path, val)
			if err != nil {
				return err
			}
			changed = opChanged
		case jsonOpReplace:
			val, err := evalJSONValueExpr(meta, op.ValueExpr)
			if err != nil {
				return err
			}
			opChanged, err := jsonReplace(obj, op.Path, val)
			if err != nil {
				return err
			}
			changed = opChanged
		case jsonOpSetIfAbsent:
			exists, err := jsonPathExists(obj, op.Path)
			if err != nil {
				return err
			}
			if exists {
				continue
			}
			val, err := evalJSONValueExpr(meta, op.ValueExpr)
			if err != nil {
				return err
			}
			opChanged, err := jsonSet(obj, op.Path, val)
			if err != nil {
				return err
			}
			changed = opChanged
		case jsonOpDel:
			opChanged, err := jsonDel(obj, op.Path)
			if err != nil {
				return err
			}
			changed = opChanged
		case jsonOpRename:
			opChanged, err := jsonRename(obj, op.FromPath, op.ToPath)
			if err != nil {
				return err
			}
			changed = opChanged
		default:
			// validated at load time; ignore unknown here
		}
		recordJSONOpChange(changed, op, counts, i)
	}
	return nil
}
