package apitransform

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"strings"
)

// DecodeResponseBody decodes an upstream response body based on Content-Encoding.
// body may be nil or empty; contentEncoding is not pre-trimmed (TrimSpace is applied internally).
// Returns (body, false, nil) for identity or empty encoding.
// Returns (decoded, true, nil) for gzip.
// Returns (nil, false, err) for unsupported encodings or decompression errors.
func DecodeResponseBody(body []byte, contentEncoding string) ([]byte, bool, error) {
	switch strings.ToLower(strings.TrimSpace(contentEncoding)) {
	case "", "identity":
		return body, false, nil
	case "gzip":
		gr, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			return nil, false, err
		}
		defer func() { _ = gr.Close() }()
		decoded, err := io.ReadAll(gr)
		if err != nil {
			return nil, false, err
		}
		return decoded, true, nil
	default:
		return nil, false, fmt.Errorf("unsupported Content-Encoding %q", contentEncoding)
	}
}

// ResponseBodyLooksLikeJSON reports whether the response body should be treated as a JSON object body.
// contentType is not pre-normalized; TrimSpace and ToLower are applied internally.
// body may be nil or empty; returns false for empty bodies without a JSON content-type.
func ResponseBodyLooksLikeJSON(contentType string, body []byte) bool {
	ctLower := strings.ToLower(strings.TrimSpace(contentType))
	trim := bytes.TrimSpace(body)
	if strings.Contains(ctLower, "json") {
		return true
	}
	return len(trim) > 0 && trim[0] == '{'
}

// ApplyResponseJSONOpsBody applies JSON ops on an object-root response payload.
// body may be nil; returns (nil, false, nil) in that case without calling apply.
// apply must be non-nil when body is non-nil; it receives body and returns the transformed object.
func ApplyResponseJSONOpsBody(
	body map[string]any,
	apply func(map[string]any) (map[string]any, error),
) (map[string]any, bool, error) {
	if body == nil {
		return nil, false, nil
	}

	out, err := apply(body)
	if err != nil {
		return nil, false, err
	}
	return out, true, nil
}
