package proxy

import "bytes"

// limitedBuffer is a bytes.Buffer that stops accepting writes after limit bytes.
// limit must be > 0 for any data to be retained; limit <= 0 discards all writes.
type limitedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

// Write appends up to limit bytes of p to the buffer, silently discarding the remainder.
// Always returns (len(p), nil) to satisfy io.Writer. b must be non-nil.
func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.limit <= 0 {
		return len(p), nil
	}
	remain := b.limit - b.buf.Len()
	if remain <= 0 {
		b.truncated = true
		return len(p), nil
	}
	if len(p) > remain {
		_, _ = b.buf.Write(p[:remain])
		b.truncated = true
		return len(p), nil
	}
	_, _ = b.buf.Write(p)
	return len(p), nil
}

func (b *limitedBuffer) Bytes() []byte   { return b.buf.Bytes() }
func (b *limitedBuffer) Truncated() bool { return b.truncated }

// tailBuffer keeps the last limit bytes written, discarding earlier bytes as new ones arrive.
// limit must be > 0 for any data to be retained; limit <= 0 discards all writes.
type tailBuffer struct {
	limit int
	buf   []byte
}

// Write appends p to the tail buffer, evicting the oldest bytes when the buffer exceeds limit.
// Always returns (len(p), nil) to satisfy io.Writer. b must be non-nil.
func (b *tailBuffer) Write(p []byte) (int, error) {
	if b.limit <= 0 {
		return len(p), nil
	}
	if len(p) >= b.limit {
		b.buf = append(b.buf[:0], p[len(p)-b.limit:]...)
		return len(p), nil
	}
	if len(b.buf)+len(p) <= b.limit {
		b.buf = append(b.buf, p...)
		return len(p), nil
	}
	needDrop := len(b.buf) + len(p) - b.limit
	b.buf = append(b.buf[needDrop:], p...)
	return len(p), nil
}

func (b *tailBuffer) Bytes() []byte { return b.buf }
func (b *tailBuffer) Len() int      { return len(b.buf) }
