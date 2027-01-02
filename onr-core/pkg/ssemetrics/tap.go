// Package ssemetrics provides Tap, a transport-agnostic SSE framing parser that
// extracts complete event payloads from a raw byte stream or pre-split lines and
// dispatches them to registered handlers.
//
// Typical usage:
//
//	tap := ssemetrics.NewTap(
//	    ssemetrics.WithEventDataHandler(myMetricsExtractor), // receives event name + JSON payload
//	    ssemetrics.WithDataHandler(myBillingHook),           // receives JSON payload only
//	)
//	// feed raw upstream bytes; tap observes them without consuming the stream
//	src = io.TeeReader(src, tap)
//	defer tap.Finish()
//
// NewTap always returns a non-nil *Tap. If both handlers are absent the tap still
// parses SSE framing correctly and dispatches nothing — callers never need to nil-check.
package ssemetrics

import (
	"bytes"
	"strings"
)

var (
	sseFieldSep   = []byte(":")      // SSE field/value separator
	sseDataField  = []byte("data")   // SSE "data" field name
	sseEventField = []byte("event")  // SSE "event" field name
	tapDoneMarker = []byte("[DONE]") // terminal SSE sentinel
	sseNewline    = []byte{'\n'}     // separator for multi-line data payloads
)

// EventDataHandler consumes one complete SSE event/data JSON payload together
// with the current SSE event name. Use this handler when metrics or extraction
// rules depend on event filters such as "response.completed".
type EventDataHandler interface {
	OnSSEEventDataJSON(event string, payload []byte) error
}

// DataHandler consumes one complete SSE data JSON payload without the SSE event
// name. Use this only for payload-level side effects that do not need event
// filtering, such as recording the latest raw upstream chunk.
type DataHandler interface {
	OnSSEDataJSON(payload []byte) error
}

type handlerFinisher interface {
	Finish()
}

type EventDataHandlerChain struct {
	handlers []EventDataHandler
}

// NewEventDataHandlerChain builds a chain of EventDataHandlers that are each called in order.
// Each element of handlers must not be nil; a nil element will panic on the first dispatch.
// next-router is the only consumer of this package and never passes nil handlers.
func NewEventDataHandlerChain(handlers ...EventDataHandler) *EventDataHandlerChain {
	chain := &EventDataHandlerChain{}
	chain.handlers = append(chain.handlers, handlers...)
	return chain
}

// OnSSEEventDataJSON dispatches to each handler in order.
// h must not be nil; all handlers must not be nil (see NewEventDataHandlerChain).
func (h *EventDataHandlerChain) OnSSEEventDataJSON(event string, payload []byte) error {
	for _, handler := range h.handlers {
		_ = handler.OnSSEEventDataJSON(event, payload)
	}
	return nil
}

// Finish calls Finish on each handler that implements handlerFinisher.
// h must not be nil; NewEventDataHandlerChain always returns a non-nil chain.
func (h *EventDataHandlerChain) Finish() {
	for _, handler := range h.handlers {
		if finisher, ok := handler.(handlerFinisher); ok {
			finisher.Finish()
		}
	}
}

type DataHandlerChain struct {
	handlers []DataHandler
}

// NewDataHandlerChain builds a chain of DataHandlers that are each called in order.
// Each element of handlers must not be nil; a nil element will panic on the first dispatch.
// next-router is the only consumer of this package and never passes nil handlers.
func NewDataHandlerChain(handlers ...DataHandler) *DataHandlerChain {
	chain := &DataHandlerChain{}
	chain.handlers = append(chain.handlers, handlers...)
	return chain
}

// OnSSEDataJSON dispatches to each handler in order.
// h must not be nil; all handlers must not be nil (see NewDataHandlerChain).
func (h *DataHandlerChain) OnSSEDataJSON(payload []byte) error {
	for _, handler := range h.handlers {
		_ = handler.OnSSEDataJSON(payload)
	}
	return nil
}

// Finish calls Finish on each handler that implements handlerFinisher.
// h must not be nil; NewDataHandlerChain always returns a non-nil chain.
func (h *DataHandlerChain) Finish() {
	for _, handler := range h.handlers {
		if finisher, ok := handler.(handlerFinisher); ok {
			finisher.Finish()
		}
	}
}

// Tap incrementally parses SSE framing and forwards complete event/data payloads.
//
// It is intentionally transport-agnostic: callers may feed raw bytes via Write,
// or pre-split logical lines via ProcessLine.
type Tap struct {
	eventDataHandler EventDataHandler
	dataHandler      DataHandler

	lineBuf  []byte
	curEvent string
	curData  [][]byte
}

// Option customizes a Tap. Options are only valid when passed to NewTap, which
// always calls them with a non-nil *Tap. A nil Option func must not be passed
// to NewTap; it will panic. WithDataHandler and WithEventDataHandler always
// return non-nil closures. next-router is the only consumer and never passes nil.
type Option func(*Tap)

// WithDataHandler registers a payload-only handler. The handler receives the
// joined data payload after SSE framing is parsed, but it does not receive the
// event name. dataHandler must not be nil.
// t is guaranteed non-nil: NewTap always passes a freshly allocated *Tap.
func WithDataHandler(dataHandler DataHandler) Option {
	return func(t *Tap) {
		t.dataHandler = dataHandler
	}
}

// WithEventDataHandler registers a handler that receives both the current SSE
// event name and the joined data payload. Prefer this for metrics extraction,
// finish-reason extraction, and stream format checks that may use event filters.
// eventdataHandler must not be nil.
// t is guaranteed non-nil: NewTap always passes a freshly allocated *Tap.
func WithEventDataHandler(eventdataHandler EventDataHandler) Option {
	return func(t *Tap) {
		t.eventDataHandler = eventdataHandler
	}
}

// NewTap constructs a shared SSE framing tap. Always returns a non-nil *Tap.
func NewTap(opt ...Option) *Tap {
	t := &Tap{}
	for _, opt := range opt {
		opt(t) // opt is never nil (see Option type); t is always non-nil (freshly allocated above)
	}
	return t
}

// Write feeds raw SSE bytes into the tap.
// t must not be nil; NewTap always returns a non-nil *Tap.
func (t *Tap) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	total := len(p)
	for len(p) > 0 {
		idx := bytes.IndexByte(p, '\n')
		if idx < 0 {
			t.lineBuf = append(t.lineBuf, p...)
			break
		}
		t.lineBuf = append(t.lineBuf, p[:idx]...)
		t.processLineBytes(bytes.TrimRight(t.lineBuf, "\r"))
		t.lineBuf = t.lineBuf[:0]
		p = p[idx+1:]
	}
	return total, nil
}

// ProcessLine feeds one logical SSE line into the tap.
// t must not be nil; NewTap always returns a non-nil *Tap.
func (t *Tap) ProcessLine(line string) {
	t.processLineBytes([]byte(strings.TrimRight(line, "\r")))
}

// Finish flushes any buffered line/event state.
// t must not be nil; NewTap always returns a non-nil *Tap.
func (t *Tap) Finish() {
	if len(t.lineBuf) > 0 {
		// TrimRight strips a trailing \r left by a CRLF stream that ended without
		// a final \n. If lineBuf is only \r, TrimRight yields an empty slice, which
		// processLineBytes treats as a blank line and calls flush() — dispatching any
		// buffered event rather than silently dropping it.
		t.processLineBytes(bytes.TrimRight(t.lineBuf, "\r"))
		t.lineBuf = t.lineBuf[:0]
	}
	t.flush()
	t.finishHandlers()
}

func (t *Tap) processLineBytes(line []byte) {
	// Blank line: event boundary. Callers have already stripped the trailing \r,
	// so a blank line always arrives as an empty slice.
	// Blank line (including whitespace-only lines) marks an event boundary.
	// The base used TrimSpace here; preserving that so a line of spaces between
	// two events still flushes the first event rather than silently concatenating
	// both payloads under the second event name.
	if len(bytes.TrimSpace(line)) == 0 {
		t.flush()
		return
	}
	// bytes.Cut scans the line once for the first ':' and splits on it.
	// Lines with no ':' (comments like ": keepalive" have field="") and
	// unrecognised fields are silently ignored per the SSE spec.
	field, value, ok := bytes.Cut(line, sseFieldSep)
	if !ok {
		return
	}
	value = bytes.TrimSpace(value)
	if bytes.Equal(field, sseDataField) {
		// line is backed by lineBuf, which is reused by Write for the next SSE
		// line. Keep an owned copy so multi-line data payloads are not overwritten.
		t.curData = append(t.curData, append([]byte(nil), value...))
	} else if bytes.Equal(field, sseEventField) {
		t.curEvent = string(value)
	}
}

func (t *Tap) flush() {
	if len(t.curData) == 0 {
		t.curEvent = ""
		return
	}
	payload := bytes.TrimSpace(bytes.Join(t.curData, sseNewline))
	t.curData = t.curData[:0]
	if len(payload) == 0 || bytes.Equal(payload, tapDoneMarker) {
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

func (t *Tap) finishHandlers() {
	if finisher, ok := t.dataHandler.(handlerFinisher); ok {
		finisher.Finish()
	}
	if finisher, ok := t.eventDataHandler.(handlerFinisher); ok {
		finisher.Finish()
	}
}
