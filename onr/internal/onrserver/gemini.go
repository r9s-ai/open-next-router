package onrserver

import (
	"bytes"
	"io"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/r9s-ai/open-next-router/onr-core/pkg/requestid"
	"github.com/r9s-ai/open-next-router/onr-core/pkg/trafficdump"
	"github.com/r9s-ai/open-next-router/onr/internal/auth"
	"github.com/r9s-ai/open-next-router/onr/internal/meterry"
	"github.com/r9s-ai/open-next-router/onr/internal/proxy"
	"github.com/r9s-ai/open-next-router/pkg/config"
)

// makeGeminiHandler returns a Gin handler for the native Gemini API endpoint.
// It parses the {model}:{action} path, resolves the API variant, enforces billing,
// selects a provider, proxies the request, and enqueues a billing event.
// cfg, st, and pclient must be non-nil. requestIDHeaderKey is resolved internally.
// billing may be nil (billing is skipped).
func makeGeminiHandler(cfg *config.Config, st *state, pclient *proxy.Client, requestIDHeaderKey string, billing *meterry.Client) gin.HandlerFunc {
	requestIDHeaderKey = requestid.ResolveHeaderKey(requestIDHeaderKey)
	return func(c *gin.Context) {
		model, action, err := parseGeminiModelAction(c.Param("path"))
		if err != nil {
			writeOpenAIError(c, requestIDHeaderKey, "invalid_path", err.Error())
			return
		}
		if mo := auth.TokenModelOverride(c); mo != "" {
			model = mo
		}

		api, stream, ok := geminiAPIFromAction(action)
		if !ok {
			writeOpenAIError(
				c,
				requestIDHeaderKey,
				"unsupported_gemini_action",
				"unsupported gemini action: "+action,
			)
			return
		}

		// Gemini native streaming requires `alt=sse`.
		// If the client doesn't provide it, add it by default for better ergonomics.
		if stream && c.Request != nil && c.Request.URL != nil {
			q := c.Request.URL.Query()
			if strings.TrimSpace(q.Get("alt")) == "" {
				q.Set("alt", "sse")
				c.Request.URL.RawQuery = q.Encode()
			}
		}

		c.Set("onr.api", api)
		c.Set("onr.model", model)
		c.Set("onr.stream", stream)

		bodyBytes, _, _, err := peekJSONBody(c)
		if err != nil {
			writeOpenAIError(c, requestIDHeaderKey, "invalid_json", err.Error())
			return
		}
		if !enforceBillingBalance(cfg, billing, c, requestIDHeaderKey) {
			return
		}

		if rec := trafficdump.FromContext(c); rec != nil && rec.MaxBytes() > 0 {
			ct := ""
			if c.Request != nil {
				ct = c.Request.Header.Get("Content-Type")
			}
			limited, truncated := trafficdump.LimitBytes(bodyBytes, rec.MaxBytes())
			binary := trafficdump.IsBinaryPayload(ct, limited)
			trafficdump.AppendOriginRequest(c, limited, binary, truncated)
		}

		// restore body for downstream proxy layer
		c.Request.Body = io.NopCloser(bytes.NewReader(bodyBytes))

		provider, source := selectProvider(st, auth.TokenProvider(c), c.GetHeader("x-onr-provider"), model)
		c.Set("onr.provider", provider)
		c.Set("onr.provider_source", source)
		if provider == "" {
			writeOpenAIError(
				c,
				requestIDHeaderKey,
				"provider_not_selected",
				"no provider selected: set x-onr-provider or configure models.yaml",
			)
			return
		}

		kname := ""
		kval := ""
		kbase := ""
		kcredFile := ""
		klocation := ""
		kawsAK := ""
		kawsSK := ""
		kawsSession := ""
		kawsRegion := ""
		if uk := auth.TokenUpstreamKey(c); uk != "" {
			kname = "byok"
			kval = uk
		} else {
			keys := st.Keys()
			k, ok := keys.NextKey(provider)
			if !ok {
				writeOpenAIError(c, requestIDHeaderKey, "missing_upstream_key", "no upstream key for provider: "+provider)
				return
			}
			kname = k.Name
			kval = k.Value
			kbase = k.BaseURLOverride
			kcredFile = k.CredentialFile
			klocation = k.Location
			kawsAK = k.AWSAccessKeyID
			kawsSK = k.AWSSecretAccessKey
			kawsSession = k.AWSSessionToken
			kawsRegion = k.AWSRegion
		}

		res, perr := pclient.ProxyJSON(c, provider, proxy.ProviderKey{
			Name:               kname,
			Value:              kval,
			BaseURLOverride:    kbase,
			CredentialFile:     kcredFile,
			Location:           klocation,
			AWSAccessKeyID:     kawsAK,
			AWSSecretAccessKey: kawsSK,
			AWSSessionToken:    kawsSession,
			AWSRegion:          kawsRegion,
		}, api, stream)
		if perr != nil {
			writeProxyError(c, requestIDHeaderKey, perr)
			return
		}
		setProxyResultContext(c, res)
		enqueueBillingEvent(cfg, billing, c, res)

		_ = cfg
	}
}

// parseGeminiModelAction splits a Gemini route path parameter into model and action components.
// pathParam is TrimSpace'd and the leading "/" is stripped internally; raw values are accepted.
// Expected format: "{model}:{action}" (e.g. "gemini-2.0-flash:generateContent").
// Returns an error when the path is empty or does not contain ":".
func parseGeminiModelAction(pathParam string) (model string, action string, err error) {
	p := strings.TrimSpace(pathParam)
	p = strings.TrimPrefix(p, "/")
	if p == "" {
		return "", "", errString("missing gemini path")
	}
	// Expect: {model}:{action} (e.g. gemini-2.0-flash:generateContent)
	parts := strings.SplitN(p, ":", 2)
	if len(parts) != 2 {
		return "", "", errString("invalid gemini path, expected /models/{model}:{action}")
	}
	model = strings.TrimSpace(parts[0])
	action = strings.TrimSpace(parts[1])
	if model == "" || action == "" {
		return "", "", errString("invalid gemini path, expected /models/{model}:{action}")
	}
	return model, action, nil
}

// geminiAPIFromAction maps a Gemini action string to the internal API identifier and stream flag.
// action is TrimSpace'd and lowercased internally; raw values are accepted.
// Returns ok=false for unrecognized actions.
func geminiAPIFromAction(action string) (api string, stream bool, ok bool) {
	a := strings.ToLower(strings.TrimSpace(action))
	switch {
	case strings.HasPrefix(a, "generatecontent"):
		return "gemini.generateContent", false, true
	case strings.HasPrefix(a, "streamgeneratecontent"):
		return "gemini.streamGenerateContent", true, true
	default:
		return "", false, false
	}
}

type errString string

func (e errString) Error() string { return string(e) }
