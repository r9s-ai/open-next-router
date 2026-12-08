package apitransform

import (
	"bufio"
	"bytes"
	"strings"
	"testing"

	"github.com/r9s-ai/open-next-router/onr-core/pkg/dslconfig"
)

// readBoundedSSELineFragments is the collect-then-join alternative to
// readBoundedSSELine, kept here for comparison benchmarks. It accumulates each
// ReadLine fragment into a [][]byte slice and calls bytes.Join once at the end.
// Despite the single final join, benchmarks show it is slower and allocates
// more than the append approach: on the common path (single fragment) it adds
// one extra [][]byte allocation, and on the multi-fragment path each fragment
// becomes a separate heap object before the join allocates the final buffer —
// roughly 2.5× more allocations overall.
func readBoundedSSELineFragments(br *bufio.Reader) ([]byte, error) { //nolint:unparam
	var fragments [][]byte
	total := 0
	for {
		fragment, isPrefix, err := br.ReadLine()
		total += len(fragment)
		if total > dslconfig.MaxSSELineBytes {
			return nil, dslconfig.ErrSSELineTooLong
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

// BenchmarkReadBoundedSSELine_Short measures the common hot path: a 22-byte
// content line that fits entirely within the bufio buffer, so ReadLine returns
// in one call with isPrefix=false.
//
//	go test ./pkg/apitransform/ -run='^$' -bench=BenchmarkReadBoundedSSELine -benchmem
func BenchmarkReadBoundedSSELine_Short(b *testing.B) {
	// ReadLine strips the terminator; the reader must contain the raw '\n'.
	raw := []byte("data: {\"delta\":\"hello\"}\n") // 23 bytes in; 22 bytes out
	rd := bufio.NewReaderSize(bytes.NewReader(nil), 4096)
	b.SetBytes(int64(len(raw) - 1)) // measure content bytes returned
	b.ReportAllocs()
	for b.Loop() {
		rd.Reset(bytes.NewReader(raw))
		_, _ = readBoundedSSELine(rd)
	}
}

// BenchmarkReadBoundedSSELineFragments_Short is the same workload against the
// collect-then-join alternative. Compare with BenchmarkReadBoundedSSELine_Short.
func BenchmarkReadBoundedSSELineFragments_Short(b *testing.B) {
	raw := []byte("data: {\"delta\":\"hello\"}\n")
	rd := bufio.NewReaderSize(bytes.NewReader(nil), 4096)
	b.SetBytes(int64(len(raw) - 1))
	b.ReportAllocs()
	for b.Loop() {
		rd.Reset(bytes.NewReader(raw))
		_, _ = readBoundedSSELineFragments(rd)
	}
}

// BenchmarkReadBoundedSSELine_MultiFragment measures the multi-fragment path:
// a 1 MiB content line through a 4096-byte bufio buffer, forcing ~256 ReadLine
// calls with isPrefix=true and exercising append's amortised growth at scale.
func BenchmarkReadBoundedSSELine_MultiFragment(b *testing.B) {
	raw := []byte(strings.Repeat("x", 1*1024*1024) + "\n") // ~256 × 4096-byte fragments
	rd := bufio.NewReaderSize(bytes.NewReader(nil), 4096)
	b.SetBytes(int64(len(raw) - 1))
	b.ReportAllocs()
	for b.Loop() {
		rd.Reset(bytes.NewReader(raw))
		_, _ = readBoundedSSELine(rd)
	}
}

// BenchmarkReadBoundedSSELineFragments_MultiFragment is the same multi-fragment
// workload against the collect-then-join alternative.
func BenchmarkReadBoundedSSELineFragments_MultiFragment(b *testing.B) {
	raw := []byte(strings.Repeat("x", 1*1024*1024) + "\n")
	rd := bufio.NewReaderSize(bytes.NewReader(nil), 4096)
	b.SetBytes(int64(len(raw) - 1))
	b.ReportAllocs()
	for b.Loop() {
		rd.Reset(bytes.NewReader(raw))
		_, _ = readBoundedSSELineFragments(rd)
	}
}
