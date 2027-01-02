package proxy

import (
	"net/http"
	"sync"
	"time"

	"github.com/r9s-ai/open-next-router/onr-core/pkg/dslconfig"
	"github.com/r9s-ai/open-next-router/onr-core/pkg/oauthclient"
	"github.com/r9s-ai/open-next-router/onr-core/pkg/pricing"
	"github.com/r9s-ai/open-next-router/onr-core/pkg/usageestimate"
	"github.com/r9s-ai/open-next-router/onr/internal/logx"
)

const (
	contentEncodingIdentity = "identity"
	contentEncodingGzip     = "gzip"
	contentTypeJSON         = "application/json"
)

// ProviderKey holds the credentials and routing overrides for a single upstream provider key.
// All string fields are raw; they are TrimSpace'd internally by buildProxyCtx before use.
// Value must be non-empty for non-credential-file providers; CredentialFile is the
// path to a Google service-account JSON file (mutually exclusive with Value for Vertex AI).
type ProviderKey struct {
	Name               string
	Value              string
	BaseURLOverride    string
	CredentialFile     string
	Location           string
	AWSAccessKeyID     string
	AWSSecretAccessKey string
	AWSSessionToken    string
	AWSRegion          string
}

// Result holds the outcome of a ProxyJSON call.
// All fields are populated by the response-handling paths before returning.
// Usage and Cost may be nil when usage or pricing data could not be extracted.
type Result struct {
	Provider       string
	ProviderKey    string
	ProviderSource string
	API            string
	Stream         bool
	Model          string
	Status         int
	LatencyMs      int64
	Usage          map[string]any
	UsageStage     string
	FinishReason   string
	Cost           map[string]any
	TTFTMs         int64
	TPS            float64
}

// Client is the stateful proxy that forwards JSON API requests to upstream providers.
// HTTP must be non-nil or http.DefaultClient is used. Registry must be non-nil and
// populated before any ProxyJSON call. ReadTimeout and WriteTimeout must be > 0 for
// proper timeout enforcement. All other fields are optional and may be zero/nil.
type Client struct {
	HTTP         *http.Client
	ReadTimeout  time.Duration
	WriteTimeout time.Duration
	Registry     *dslconfig.Registry
	UsageEst     *usageestimate.Config

	// ProxyByProvider maps provider name -> outbound HTTP proxy URL.
	// Example: {"openai": "http://127.0.0.1:7890"}.
	ProxyByProvider map[string]string

	OAuthTokenPersistEnabled bool
	OAuthTokenPersistDir     string

	mu          sync.Mutex
	httpByProxy map[string]*http.Client

	oauthMu     sync.Mutex
	oauthClient *oauthclient.Client

	pricingMu      sync.RWMutex
	pricing        *pricing.Resolver
	pricingEnabled bool

	SystemLogger *logx.SystemLogger
}
