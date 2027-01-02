package dslmeta

import (
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/r9s-ai/open-next-router/onr-core/pkg/requestcanon"
)

type TaskMeta struct {
	ID         string
	UpstreamID string
}

type ModelChannelMaxPrice struct {
	Prompt     *float64
	Completion *float64
	Request    *float64
	Image      *float64
}

// Meta is the minimal context required by the DSL engine.
// It is intentionally small to keep open-next-router decoupled from other projects.
type Meta struct {
	// API is the logical API type, e.g. "chat.completions" / "claude.messages".
	API string

	// IsStream indicates whether the request is streaming.
	IsStream bool

	// BaseURL is the upstream base URL. If empty, the provider config default is used.
	BaseURL string

	// APIKey is the selected upstream key (token) used by auth directives.
	APIKey string

	// OAuthAccessToken is the runtime OAuth access token resolved by oauth directives.
	OAuthAccessToken string

	// OAuthCacheKey is the runtime cache identity for OAuth token refresh/invalidation.
	OAuthCacheKey string

	// CredentialFile is the local credential file path used by credential-aware providers.
	CredentialFile string

	// CredentialJSON is the credential JSON content supplied by the caller.
	CredentialJSON string

	// CredentialProjectID is the normalized project_id parsed from the credential.
	CredentialProjectID string

	// ChannelLocation is the provider location/region attached to the selected channel.
	ChannelLocation string

	ModelChannelMaxPrice *ModelChannelMaxPrice

	// AWSAccessKeyID is the selected AWS access key id for SigV4 providers.
	AWSAccessKeyID string

	// AWSSecretAccessKey is the selected AWS secret access key for SigV4 providers.
	AWSSecretAccessKey string

	// AWSSessionToken is the optional AWS session token for temporary credentials.
	AWSSessionToken string

	// AWSRegion is the selected AWS region for SigV4 providers.
	AWSRegion string

	// UpstreamTransport selects the runtime transport implementation.
	UpstreamTransport string

	// OriginModelName is the original request model.
	OriginModelName string

	// DSLModelMapped is the mapped model name after applying model_map.
	DSLModelMapped string

	// Task exposes a narrow runtime task context for long-running operation routes.
	Task TaskMeta

	// RequestURLPath is the request path (and query), e.g. "/v1/chat/completions?x=1".
	// DSL routing directives can rewrite it via set_path/set_query/del_query.
	RequestURLPath string

	// RequestContentType is the raw Content-Type of the incoming request body.
	RequestContentType string

	// RequestBody holds the original request body bytes when available.
	// It is used by request-side usage extraction.
	RequestBody []byte

	// RequestHeaders holds the original downstream request headers when available.
	RequestHeaders http.Header

	// DerivedUsage carries runtime-derived usage signals that are not directly
	// available from request/response JSON, such as audio duration from binary
	// response bodies.
	DerivedUsage map[string]any

	StartTime time.Time

	requestRootOnce sync.Once
	requestRoot     map[string]any
}

// Clone returns a deep copy of src.
// src may be nil; a fresh empty Meta is returned in that case.
// RequestRoot (if already parsed) is copied via SetRequestRoot so the Once
// guard fires immediately on the new instance.
func Clone(src *Meta) *Meta {
	if src == nil {
		return &Meta{}
	}
	out := &Meta{
		API:                 src.API,
		IsStream:            src.IsStream,
		BaseURL:             src.BaseURL,
		APIKey:              src.APIKey,
		OAuthAccessToken:    src.OAuthAccessToken,
		OAuthCacheKey:       src.OAuthCacheKey,
		CredentialFile:      src.CredentialFile,
		CredentialJSON:      src.CredentialJSON,
		CredentialProjectID: src.CredentialProjectID,
		ChannelLocation:     src.ChannelLocation,
		AWSAccessKeyID:      src.AWSAccessKeyID,
		AWSSecretAccessKey:  src.AWSSecretAccessKey,
		AWSSessionToken:     src.AWSSessionToken,
		AWSRegion:           src.AWSRegion,
		UpstreamTransport:   src.UpstreamTransport,
		OriginModelName:     src.OriginModelName,
		DSLModelMapped:      src.DSLModelMapped,
		Task:                src.Task,
		RequestURLPath:      src.RequestURLPath,
		RequestContentType:  src.RequestContentType,
		RequestBody:         src.RequestBody,
		RequestHeaders:      cloneHeader(src.RequestHeaders),
		DerivedUsage:        cloneMap(src.DerivedUsage),
		StartTime:           src.StartTime,
	}
	if src.requestRoot != nil {
		out.SetRequestRoot(src.requestRoot)
	}
	return out
}

// RequestRoot requires a non-nil Meta receiver.
// It lazily parses and caches the request body as a request-side root object.
// It supports JSON objects and multipart form values.
func (m *Meta) RequestRoot() map[string]any {
	m.requestRootOnce.Do(func() {
		m.requestRoot = parseRequestRoot(m.RequestBody, m.RequestContentType)
	})
	return m.requestRoot
}

// SetRequestRoot requires a non-nil Meta receiver.
// It preloads the cached request-side root when it has already been parsed by an upstream caller.
func (m *Meta) SetRequestRoot(root map[string]any) {
	m.requestRoot = root
	m.requestRootOnce.Do(func() {})
}

// parseRequestRoot parses body into a request-side root map.
// body may be nil or empty (returns nil).
// contentType is the raw Content-Type header value and may be empty.
func parseRequestRoot(body []byte, contentType string) map[string]any {
	return requestcanon.ParseRoot(body, contentType)
}

// RequestHasUploadedFile reports whether the client's multipart request carried
// a file under the given form field.
//
// Uploaded files are not part of the request root: canonicalization discards
// them so that ordinary passthrough never buffers an upload. Routing still has
// to know whether one was sent — upstreams split text-to-video and
// image-to-video across different endpoints — and routing runs before
// req_inline_file has had a chance to put the bytes in the root.
// m must not be nil.
func (m *Meta) RequestHasUploadedFile(field string) bool {
	if m == nil || strings.TrimSpace(field) == "" {
		return false
	}
	if !requestcanon.IsMultipartFormData(m.RequestContentType) {
		return false
	}
	snapshot, err := requestcanon.Inspect(m.RequestBody, m.RequestContentType, requestcanon.InspectOptions{AllowNonJSON: true})
	if err != nil || snapshot == nil {
		return false
	}
	for _, name := range snapshot.FileFields {
		if name == field {
			return true
		}
	}
	return false
}

// cloneHeader returns a shallow copy of in with each value slice also copied.
// in may be nil; nil is returned in that case.
func cloneHeader(in http.Header) http.Header {
	if in == nil {
		return nil
	}
	out := make(http.Header, len(in))
	for k, vals := range in {
		cp := make([]string, len(vals))
		copy(cp, vals)
		out[k] = cp
	}
	return out
}

// cloneMap returns a shallow copy of in.
// in may be nil; nil is returned in that case.
func cloneMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
