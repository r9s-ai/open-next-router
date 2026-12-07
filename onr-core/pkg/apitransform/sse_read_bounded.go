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
func readBoundedSSELine(br *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		fragment, isPrefix, err := br.ReadLine()
		if len(line)+len(fragment) > dslconfig.MaxSSELineBytes {
			return nil, dslconfig.ErrSSELineTooLong
		}
		line = append(line, fragment...)
		if !isPrefix {
			return line, err
		}
		if err != nil {
			return line, err
		}
	}
}
