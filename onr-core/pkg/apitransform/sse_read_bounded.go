package apitransform

import (
	"bufio"

	"github.com/r9s-ai/open-next-router/onr-core/pkg/dslconfig"
)

// readBoundedSSELine reads one complete SSE line from br, strips the trailing
// \n or \r\n, and enforces dslconfig.MaxSSELineBytes. It returns
// dslconfig.ErrSSELineTooLong if the line exceeds the limit, (nil, io.EOF)
// when the reader is exhausted with no data, and (data, io.EOF) for the last
// unterminated line.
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
func readBoundedSSELine(br *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		fragment, isPrefix, err := br.ReadLine()
		if len(line)+len(fragment) > dslconfig.MaxSSELineBytes {
			return nil, dslconfig.ErrSSELineTooLong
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
