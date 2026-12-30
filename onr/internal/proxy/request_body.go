package proxy

import (
	"github.com/r9s-ai/open-next-router/onr-core/pkg/requestcanon"
)

type RequestBodyInfo = *requestcanon.Snapshot

// InspectRequestBody parses bodyBytes using the given contentType and returns a Snapshot
// with the request's root JSON object, model, and stream flag.
// bodyBytes may be nil or empty. contentType is used verbatim (not TrimSpace'd).
// allowNonJSON permits non-JSON content types (e.g. multipart/form-data).
func InspectRequestBody(bodyBytes []byte, contentType string, allowNonJSON bool) (RequestBodyInfo, error) {
	return requestcanon.Inspect(bodyBytes, contentType, requestcanon.InspectOptions{AllowNonJSON: allowNonJSON})
}
