package web

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/r9s-ai/open-next-router/onr-admin/internal/providersource"
	adminservice "github.com/r9s-ai/open-next-router/onr-admin/internal/service"
	"github.com/r9s-ai/open-next-router/onr-admin/internal/store"
	"github.com/r9s-ai/open-next-router/onr-core/pkg/dslconfig"
	"github.com/r9s-ai/open-next-router/onr-core/pkg/dsllang"
	cfgpkg "github.com/r9s-ai/open-next-router/pkg/config"
	"github.com/r9s-ai/open-next-router/pkg/controlplane"
)

const (
	defaultDumpsDir    = "./dumps"
	defaultListen      = "0.0.0.0:3310"
	defaultAPIBaseURL  = "http://127.0.0.1:3300"
	envAPIBaseURL      = "ONR_ADMIN_WEB_CURL_API_BASE_URL"
	envListen          = "ONR_ADMIN_WEB_LISTEN"
	dumpBodyLimitBytes = 2 * 1024 * 1024
)

var providerNamePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]*$`)

type Options struct {
	ConfigPath   string
	ProvidersDir string
	Listen       string
	AdminToken   string
}

type Server struct {
	providerSource providersource.Info
	dumpsDir       string
	indexHTML      string
	mu             sync.Mutex
	adminToken     string
	requireAuth    bool
	service        *adminservice.Service
}

type providerRequest struct {
	Provider string `json:"provider"`
	Content  string `json:"content"`
}

type providerResponse struct {
	OK              bool     `json:"ok"`
	Provider        string   `json:"provider,omitempty"`
	TargetFile      string   `json:"target_file,omitempty"`
	Content         string   `json:"content,omitempty"`
	LoadedProviders []string `json:"loaded_providers,omitempty"`
	Warnings        []string `json:"warnings,omitempty"`
	Providers       []string `json:"providers,omitempty"`
	Error           string   `json:"error,omitempty"`
}

type testRequest struct {
	BaseURL       string `json:"base_url"`
	Path          string `json:"path"`
	Authorization string `json:"authorization"`
	Provider      string `json:"provider"`
	Payload       string `json:"payload"`
}

type testResponse struct {
	OK      bool              `json:"ok"`
	Status  int               `json:"status,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    string            `json:"body,omitempty"`
	Error   string            `json:"error,omitempty"`
}

type dumpByRequestIDResponse struct {
	OK        bool   `json:"ok"`
	RequestID string `json:"request_id,omitempty"`
	Path      string `json:"path,omitempty"`
	FileName  string `json:"file_name,omitempty"`
	Content   string `json:"content,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
	Error     string `json:"error,omitempty"`
}

type editorRequest struct {
	Provider string `json:"provider"`
	Content  string `json:"content"`
}

type editorHoverRequest struct {
	Provider string           `json:"provider"`
	Content  string           `json:"content"`
	Position dsllang.Position `json:"position"`
}

type editorDiagnosticsResponse struct {
	OK          bool                 `json:"ok"`
	Provider    string               `json:"provider,omitempty"`
	TargetFile  string               `json:"target_file,omitempty"`
	URI         string               `json:"uri,omitempty"`
	Diagnostics []dsllang.Diagnostic `json:"diagnostics,omitempty"`
	Error       string               `json:"error,omitempty"`
}

type editorSemanticTokensResponse struct {
	OK         bool                        `json:"ok"`
	Provider   string                      `json:"provider,omitempty"`
	TargetFile string                      `json:"target_file,omitempty"`
	URI        string                      `json:"uri,omitempty"`
	Legend     dsllang.SemanticTokenLegend `json:"legend,omitempty"`
	Tokens     dsllang.SemanticTokens      `json:"tokens,omitempty"`
	Error      string                      `json:"error,omitempty"`
}

type editorHoverResponse struct {
	OK         bool           `json:"ok"`
	Provider   string         `json:"provider,omitempty"`
	TargetFile string         `json:"target_file,omitempty"`
	URI        string         `json:"uri,omitempty"`
	Hover      *dsllang.Hover `json:"hover"`
	Error      string         `json:"error,omitempty"`
}

type editorFormatResponse struct {
	OK         bool   `json:"ok"`
	Provider   string `json:"provider,omitempty"`
	TargetFile string `json:"target_file,omitempty"`
	URI        string `json:"uri,omitempty"`
	Content    string `json:"content,omitempty"`
	Error      string `json:"error,omitempty"`
}

type adminAccessKeyInput struct {
	Name        string            `json:"name"`
	SubjectType string            `json:"subject_type"`
	SubjectID   string            `json:"subject_id"`
	ExpiresAt   string            `json:"expires_at"`
	Metadata    map[string]string `json:"metadata"`
}
type adminAccessKeyResponse struct {
	OK      bool   `json:"ok"`
	Record  any    `json:"record,omitempty"`
	Records any    `json:"records,omitempty"`
	Secret  string `json:"secret,omitempty"`
	Report  any    `json:"report,omitempty"`
	Error   string `json:"error,omitempty"`
}

// Run resolves the provider source, dumps dir, and listen address from opts,
// starts the HTTP server, and blocks until it exits. opts.ConfigPath and opts.ProvidersDir
// are TrimSpace'd internally. opts.AdminToken falls back to ONR_ADMIN_WEB_TOKEN env var.
func Run(opts Options) error {
	providersPath := resolveProviderSourcePath(opts.ConfigPath, opts.ProvidersDir)
	dumpsDir := resolveDumpsDir(opts.ConfigPath)
	defaultBaseURL := resolveDefaultAPIBaseURL()
	token := strings.TrimSpace(opts.AdminToken)
	if token == "" {
		token = strings.TrimSpace(os.Getenv("ONR_ADMIN_WEB_TOKEN"))
	}
	srv, err := newServerWithOptions(providersPath, dumpsDir, defaultBaseURL, strings.TrimSpace(opts.ConfigPath), token, true)
	if err != nil {
		return err
	}
	// Construction succeeded, so srv is non-nil even when the optional
	// admin service was omitted. Close handles that configuration.
	defer func() { _ = srv.Close() }()
	listen := resolveListenAddress(opts.Listen)
	log.Printf(
		"onr-admin web listening: url=%q providers_source=%q providers_edit_path=%q dumps_dir=%q default_curl_api_base_url=%q",
		"http://"+listen,
		srv.providerSource.SourcePath,
		srv.providerSource.EditablePath,
		dumpsDir,
		defaultBaseURL,
	)
	return http.ListenAndServe(listen, srv.Handler())
}

// NewServer creates a Server with the given providersDir and production defaults.
// Primarily used for testing. providersDir must be non-empty.
func NewServer(providersDir string) (*Server, error) {
	return newServer(providersDir, defaultDumpsDir, defaultAPIBaseURL)
}

// newServer creates a Server without auth. providersDir, dumpsDir, and defaultBaseURL
// must be non-empty. All three are TrimSpace'd by newServerWithOptions.
//
//nolint:unparam // Tests use this constructor with the embedded defaults.
func newServer(providersDir string, dumpsDir string, defaultBaseURL string) (*Server, error) {
	return newServerWithOptions(providersDir, dumpsDir, defaultBaseURL, "", "", false)
}

// newServerWithOptions constructs a Server with explicit options.
// providersDir must be non-empty. dumpsDir falls back to defaultDumpsDir when empty.
// Success returns a non-nil server. A blank cfgPath leaves the service nil.
// providersDir and dumpsDir are trimmed. defaultBaseURL is used for the UI.
// When requireAuth is true, pass the trimmed token used to gate the admin API.
func newServerWithOptions(providersDir, dumpsDir, defaultBaseURL, cfgPath, token string, requireAuth bool) (*Server, error) {
	sourcePath := strings.TrimSpace(providersDir)
	if sourcePath == "" {
		return nil, errors.New("providers source is empty")
	}
	sourceInfo, err := providersource.Resolve(sourcePath)
	if err != nil {
		return nil, err
	}
	dumpDir := strings.TrimSpace(dumpsDir)
	if dumpDir == "" {
		dumpDir = defaultDumpsDir
	}
	s := &Server{
		providerSource: sourceInfo,
		dumpsDir:       dumpDir,
		indexHTML:      renderIndexHTML(defaultBaseURL),
		adminToken:     token,
		requireAuth:    requireAuth,
	}
	if strings.TrimSpace(cfgPath) != "" {
		admin, err := adminservice.New(cfgPath)
		if err != nil {
			return nil, err
		}
		s.service = admin
	}
	return s, nil
}

// Handler returns the HTTP handler for the server, mounting the index, assets,
// and all API routes. The /api/ subtree is protected by authMiddleware.
// s must not be nil.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/app.css", s.handleAppCSS)
	mux.HandleFunc("/app.js", s.handleAppJS)
	api := http.NewServeMux()
	api.HandleFunc("/api/providers", s.handleProviders)
	api.HandleFunc("/api/provider", s.handleProvider)
	api.HandleFunc("/api/providers/validate", s.handleValidate)
	api.HandleFunc("/api/providers/save", s.handleSave)
	api.HandleFunc("/api/providers/diff", s.handleDiff)
	api.HandleFunc("/api/editor/diagnostics", s.handleEditorDiagnostics)
	api.HandleFunc("/api/editor/semantic-tokens", s.handleEditorSemanticTokens)
	api.HandleFunc("/api/editor/hover", s.handleEditorHover)
	api.HandleFunc("/api/editor/format", s.handleEditorFormat)
	api.HandleFunc("/api/test/request", s.handleTestRequest)
	api.HandleFunc("/api/dumps/by-request-id", s.handleDumpByRequestID)
	api.HandleFunc("/api/admin/overview", s.handleAdminOverview)
	api.HandleFunc("/api/admin/access-keys", s.handleAdminAccessKeys)
	api.HandleFunc("/api/admin/access-keys/migrate/dry-run", s.handleAdminMigrate)
	api.HandleFunc("/api/admin/access-keys/migrate", s.handleAdminMigrate)
	api.HandleFunc("/api/admin/access-keys/", s.handleAdminAccessKey)
	mux.Handle("/api/", s.authMiddleware(api))
	return mux
}

// Close closes the admin service (and its Redis connection). s must not be nil.
// No-op when no config was supplied at construction time (s.service is nil).
func (s *Server) Close() error {
	if s.service == nil {
		return nil
	}
	return s.service.Close()
}

// authMiddleware wraps next with Bearer token authentication when s.requireAuth is true.
// Returns 503 when ONR_ADMIN_WEB_TOKEN is unconfigured, 401 when the token does not match.
// next must be non-nil.
func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.requireAuth {
			next.ServeHTTP(w, r)
			return
		}
		token := strings.TrimSpace(s.adminToken)
		if token == "" {
			writeJSONAny(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "ONR_ADMIN_WEB_TOKEN is not configured"})
			return
		}
		got := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		if got == "" || len(got) != len(token) || subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeJSONAny(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "admin authentication required"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, http.MethodGet)
		return
	}
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, s.indexHTML)
}

func (s *Server) handleAppCSS(w http.ResponseWriter, r *http.Request) {
	writeTextAsset(w, r, "text/css; charset=utf-8", appCSS)
}

func (s *Server) handleAppJS(w http.ResponseWriter, r *http.Request) {
	writeTextAsset(w, r, "application/javascript; charset=utf-8", appJS)
}

func (s *Server) handleProviders(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, http.MethodGet)
		return
	}
	names, err := listProviders(s.providerSource)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, providerResponse{OK: false, Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, providerResponse{
		OK:        true,
		Providers: names,
	})
}

func (s *Server) handleProvider(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, http.MethodGet)
		return
	}
	provider, err := normalizeProviderName(r.URL.Query().Get("name"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, providerResponse{OK: false, Error: err.Error()})
		return
	}
	target, b, err := readProviderContent(s.providerSource, provider)
	if err != nil {
		if os.IsNotExist(err) {
			writeJSON(w, http.StatusNotFound, providerResponse{OK: false, Error: "provider file not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, providerResponse{OK: false, Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, providerResponse{
		OK:         true,
		Provider:   provider,
		TargetFile: target,
		Content:    string(b),
	})
}

func (s *Server) handleValidate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, http.MethodPost)
		return
	}
	in, err := decodeProviderRequest(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, providerResponse{OK: false, Error: err.Error()})
		return
	}
	res, target, err := s.validateCandidate(in.Provider, in.Content)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, providerResponse{OK: false, Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, providerResponse{
		OK:              true,
		Provider:        in.Provider,
		TargetFile:      target,
		LoadedProviders: res.LoadedProviders,
		Warnings:        formatWarnings(res.Warnings),
	})
}

func (s *Server) handleSave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, http.MethodPost)
		return
	}
	in, err := decodeProviderRequest(r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, providerResponse{OK: false, Error: err.Error()})
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	res, target, err := s.validateCandidate(in.Provider, in.Content)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, providerResponse{OK: false, Error: err.Error()})
		return
	}
	if err := writeProviderContent(s.providerSource, in.Provider, in.Content); err != nil {
		writeJSON(w, http.StatusInternalServerError, providerResponse{OK: false, Error: err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, providerResponse{
		OK:              true,
		Provider:        in.Provider,
		TargetFile:      target,
		LoadedProviders: res.LoadedProviders,
		Warnings:        formatWarnings(res.Warnings),
	})
}

func (s *Server) handleDiff(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, http.MethodPost)
		return
	}
	in, err := decodeProviderRequest(r)
	if err != nil {
		writeJSONAny(w, http.StatusBadRequest, providerResponse{OK: false, Error: err.Error()})
		return
	}
	target, old, err := readProviderContent(s.providerSource, in.Provider)
	if err != nil && !os.IsNotExist(err) {
		writeJSONAny(w, http.StatusInternalServerError, providerResponse{OK: false, Error: err.Error()})
		return
	}
	writeJSONAny(w, http.StatusOK, map[string]any{"ok": true, "provider": in.Provider, "target_file": target, "changed": string(old) != in.Content, "before": string(old), "after": in.Content})
}

func (s *Server) handleEditorDiagnostics(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, http.MethodPost)
		return
	}
	in, err := decodeEditorRequest(r)
	if err != nil {
		writeJSONAny(w, http.StatusBadRequest, editorDiagnosticsResponse{OK: false, Error: err.Error()})
		return
	}
	uri, target, err := s.editorDocumentURI(in.Provider)
	if err != nil {
		writeJSONAny(w, http.StatusBadRequest, editorDiagnosticsResponse{OK: false, Error: err.Error()})
		return
	}
	diagnostics := dsllang.CollectDiagnostics(uri, in.Content)
	writeJSONAny(w, http.StatusOK, editorDiagnosticsResponse{
		OK:          true,
		Provider:    in.Provider,
		TargetFile:  target,
		URI:         uri,
		Diagnostics: diagnostics,
	})
}

func (s *Server) handleEditorSemanticTokens(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, http.MethodPost)
		return
	}
	in, err := decodeEditorRequest(r)
	if err != nil {
		writeJSONAny(w, http.StatusBadRequest, editorSemanticTokensResponse{OK: false, Error: err.Error()})
		return
	}
	uri, target, err := s.editorDocumentURI(in.Provider)
	if err != nil {
		writeJSONAny(w, http.StatusBadRequest, editorSemanticTokensResponse{OK: false, Error: err.Error()})
		return
	}
	writeJSONAny(w, http.StatusOK, editorSemanticTokensResponse{
		OK:         true,
		Provider:   in.Provider,
		TargetFile: target,
		URI:        uri,
		Legend:     dsllang.CollectSemanticTokenLegend(),
		Tokens:     dsllang.CollectSemanticTokens(in.Content),
	})
}

func (s *Server) handleEditorHover(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, http.MethodPost)
		return
	}
	in, err := decodeEditorHoverRequest(r)
	if err != nil {
		writeJSONAny(w, http.StatusBadRequest, editorHoverResponse{OK: false, Error: err.Error()})
		return
	}
	uri, target, err := s.editorDocumentURI(in.Provider)
	if err != nil {
		writeJSONAny(w, http.StatusBadRequest, editorHoverResponse{OK: false, Error: err.Error()})
		return
	}
	hover, _ := dsllang.CollectHover(in.Content, in.Position)
	writeJSONAny(w, http.StatusOK, editorHoverResponse{
		OK:         true,
		Provider:   in.Provider,
		TargetFile: target,
		URI:        uri,
		Hover:      hover,
	})
}

func (s *Server) handleEditorFormat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, http.MethodPost)
		return
	}
	in, err := decodeEditorRequest(r)
	if err != nil {
		writeJSONAny(w, http.StatusBadRequest, editorFormatResponse{OK: false, Error: err.Error()})
		return
	}
	uri, target, err := s.editorDocumentURI(in.Provider)
	if err != nil {
		writeJSONAny(w, http.StatusBadRequest, editorFormatResponse{OK: false, Error: err.Error()})
		return
	}
	writeJSONAny(w, http.StatusOK, editorFormatResponse{
		OK:         true,
		Provider:   in.Provider,
		TargetFile: target,
		URI:        uri,
		Content:    dsllang.FormatText(in.Content, dsllang.FormatOptions{TabSize: 2, InsertSpaces: true}),
	})
}

func (s *Server) handleTestRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, http.MethodPost)
		return
	}
	in, err := decodeTestRequest(r)
	if err != nil {
		writeJSONAny(w, http.StatusBadRequest, testResponse{OK: false, Error: err.Error()})
		return
	}
	ctx := r.Context()
	client := &http.Client{Timeout: 60 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, in.BaseURL+in.Path, strings.NewReader(in.Payload))
	if err != nil {
		writeJSONAny(w, http.StatusBadRequest, testResponse{OK: false, Error: err.Error()})
		return
	}
	req.Header.Set("Authorization", in.Authorization)
	req.Header.Set("Content-Type", "application/json")
	if in.Provider != "" {
		req.Header.Set("x-onr-provider", in.Provider)
	}

	resp, err := client.Do(req)
	if err != nil {
		writeJSONAny(w, http.StatusBadGateway, testResponse{OK: false, Error: err.Error()})
		return
	}
	defer func() { _ = resp.Body.Close() }()

	bodyBytes, truncated, readErr := readBodyLimit(resp.Body, 2*1024*1024)
	if readErr != nil {
		writeJSONAny(w, http.StatusBadGateway, testResponse{OK: false, Error: readErr.Error()})
		return
	}
	outBody := string(bodyBytes)
	if truncated {
		outBody += "\n...[truncated]"
	}
	headers := map[string]string{}
	for k, v := range resp.Header {
		if len(v) == 0 {
			continue
		}
		headers[k] = strings.Join(v, ", ")
	}
	writeJSONAny(w, http.StatusOK, testResponse{
		OK:      true,
		Status:  resp.StatusCode,
		Headers: headers,
		Body:    outBody,
	})
}

func (s *Server) handleDumpByRequestID(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, http.MethodGet)
		return
	}
	rid := strings.TrimSpace(r.URL.Query().Get("request_id"))
	if rid == "" {
		writeJSONAny(w, http.StatusBadRequest, dumpByRequestIDResponse{OK: false, Error: "request_id is empty"})
		return
	}
	sum, found, err := store.FindDumpByRequestID(store.DumpFindOptions{
		Dir:       s.dumpsDir,
		RequestID: rid,
	})
	if err != nil {
		writeJSONAny(w, http.StatusInternalServerError, dumpByRequestIDResponse{
			OK:        false,
			RequestID: rid,
			Error:     err.Error(),
		})
		return
	}
	if !found {
		writeJSONAny(w, http.StatusNotFound, dumpByRequestIDResponse{
			OK:        false,
			RequestID: rid,
			Error:     "dump file not found",
		})
		return
	}

	path := strings.TrimSpace(sum.Path)
	if path == "" {
		writeJSONAny(w, http.StatusInternalServerError, dumpByRequestIDResponse{
			OK:        false,
			RequestID: rid,
			Error:     "dump file path is empty",
		})
		return
	}
	// #nosec G304 -- path is selected from scanned dump directory.
	f, err := os.Open(path)
	if err != nil {
		writeJSONAny(w, http.StatusInternalServerError, dumpByRequestIDResponse{
			OK:        false,
			RequestID: rid,
			Path:      path,
			Error:     err.Error(),
		})
		return
	}
	defer func() { _ = f.Close() }()

	bodyBytes, truncated, err := readBodyLimit(f, dumpBodyLimitBytes)
	if err != nil {
		writeJSONAny(w, http.StatusInternalServerError, dumpByRequestIDResponse{
			OK:        false,
			RequestID: rid,
			Path:      path,
			Error:     err.Error(),
		})
		return
	}

	content := string(bodyBytes)
	if truncated {
		content += "\n...[truncated]"
	}
	fileName := strings.TrimSpace(sum.FileName)
	if fileName == "" {
		fileName = filepath.Base(path)
	}
	requestID := strings.TrimSpace(sum.RequestID)
	if requestID == "" {
		requestID = rid
	}
	writeJSONAny(w, http.StatusOK, dumpByRequestIDResponse{
		OK:        true,
		RequestID: requestID,
		Path:      path,
		FileName:  fileName,
		Content:   content,
		Truncated: truncated,
	})
}

func (s *Server) handleAdminOverview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, http.MethodGet)
		return
	}
	if s.service == nil {
		writeJSONAny(w, http.StatusServiceUnavailable, map[string]any{"ok": false, "error": "admin service is not configured; start with --config"})
		return
	}
	o := s.service.Overview(r.Context())
	writeJSONAny(w, http.StatusOK, map[string]any{"ok": true, "redis": map[string]any{"enabled": o.RedisEnabled, "reachable": o.RedisReachable, "error": o.RedisError, "key_prefix": o.KeyPrefix, "access_key_mode": o.AccessKeyMode}, "meterry": map[string]any{"enabled": o.MeterryEnabled, "configured": o.MeterryConfigured, "reachable": o.MeterryReachable, "error": o.MeterryError, "project_id": o.ProjectID, "extractor_rule_set": o.ExtractorRuleSet}, "billing": map[string]any{"pending": o.Pending, "dead_letter": o.DeadLetter, "error": o.BillingError, "consumer_group": o.ConsumerGroup, "consumer_name": o.ConsumerName, "max_attempts": o.MaxAttempts}, "balance": map[string]any{"failure_mode": o.FailureMode, "cache_ttl_ms": o.BalanceCacheTTL.Milliseconds(), "negative_cache_ttl_ms": o.NegativeCacheTTL.Milliseconds()}, "refreshed_at": o.RefreshedAt})
}

func (s *Server) handleAdminAccessKeys(w http.ResponseWriter, r *http.Request) {
	if s.service == nil {
		writeJSONAny(w, http.StatusServiceUnavailable, adminAccessKeyResponse{Error: "admin service is not configured"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		records, e := s.service.ListAccessKeys(r.Context())
		if e != nil {
			writeJSONAny(w, http.StatusServiceUnavailable, adminAccessKeyResponse{Error: e.Error()})
			return
		}
		safe := make([]any, 0, len(records))
		for _, v := range records {
			safe = append(safe, safeAccessKey(v))
		}
		writeJSONAny(w, http.StatusOK, adminAccessKeyResponse{OK: true, Records: safe})
	case http.MethodPost:
		var in adminAccessKeyInput
		if e := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); e != nil {
			writeJSONAny(w, http.StatusBadRequest, adminAccessKeyResponse{Error: "invalid JSON"})
			return
		}
		if strings.TrimSpace(in.Name) == "" || strings.TrimSpace(in.SubjectType) == "" || strings.TrimSpace(in.SubjectID) == "" {
			writeJSONAny(w, http.StatusBadRequest, adminAccessKeyResponse{Error: "name, subject_type and subject_id are required"})
			return
		}
		var exp *time.Time
		if strings.TrimSpace(in.ExpiresAt) != "" {
			t, e := time.Parse(time.RFC3339, in.ExpiresAt)
			if e != nil || !t.After(time.Now().UTC()) {
				writeJSONAny(w, http.StatusBadRequest, adminAccessKeyResponse{Error: "expires_at must be a future RFC3339 timestamp"})
				return
			}
			exp = &t
		}
		secret, e := s.service.CreateAccessKey(r.Context(), adminservice.CreateAccessKeyInput{Name: strings.TrimSpace(in.Name), SubjectType: strings.TrimSpace(in.SubjectType), SubjectID: strings.TrimSpace(in.SubjectID), ExpiresAt: exp, Metadata: in.Metadata})
		if e != nil {
			writeJSONAny(w, http.StatusServiceUnavailable, adminAccessKeyResponse{Error: e.Error()})
			return
		}
		writeJSONAny(w, http.StatusOK, adminAccessKeyResponse{OK: true, Secret: secret})
	default:
		writeMethodNotAllowed(w, http.MethodGet)
	}
}

// safeAccessKey converts an AccessKeyRecord to a map suitable for JSON serialisation,
// omitting the secret hash and other sensitive internal fields.
func safeAccessKey(v controlplane.AccessKeyRecord) map[string]any {
	return map[string]any{"name": v.Name, "status": v.Status, "subject_type": v.SubjectType, "subject_id": v.SubjectID, "created_at": v.CreatedAt, "expires_at": v.ExpiresAt, "version": v.Version, "metadata": v.Metadata}
}

func (s *Server) handleAdminAccessKey(w http.ResponseWriter, r *http.Request) {
	if s.service == nil {
		writeJSONAny(w, http.StatusServiceUnavailable, adminAccessKeyResponse{Error: "admin service is not configured"})
		return
	}
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/admin/access-keys/"), "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		http.NotFound(w, r)
		return
	}
	name := parts[0]
	if len(parts) == 2 && parts[1] == "subject-state" {
		if r.Method != http.MethodGet {
			writeMethodNotAllowed(w, http.MethodGet)
			return
		}
		rec, e := s.service.GetAccessKey(r.Context(), name)
		if e != nil || rec == nil {
			writeJSONAny(w, http.StatusNotFound, adminAccessKeyResponse{Error: "access key not found"})
			return
		}
		st, e := s.service.SubjectState(r.Context(), rec.SubjectType, rec.SubjectID)
		if e != nil {
			writeJSONAny(w, http.StatusServiceUnavailable, adminAccessKeyResponse{Error: e.Error()})
			return
		}
		writeJSONAny(w, http.StatusOK, map[string]any{"ok": true, "state": st})
		return
	}
	if len(parts) == 2 && (parts[1] == "rotate" || parts[1] == "revoke") {
		if r.Method != http.MethodPost {
			writeMethodNotAllowed(w, http.MethodPost)
			return
		}
		if parts[1] == "revoke" {
			if err := s.service.RevokeAccessKey(r.Context(), name); err != nil {
				writeJSONAny(w, http.StatusBadRequest, adminAccessKeyResponse{Error: err.Error()})
				return
			}
			writeJSONAny(w, http.StatusOK, adminAccessKeyResponse{OK: true})
			return
		}
		secret, err := s.service.RotateAccessKey(r.Context(), name)
		if err != nil {
			writeJSONAny(w, http.StatusBadRequest, adminAccessKeyResponse{Error: err.Error()})
			return
		}
		writeJSONAny(w, http.StatusOK, adminAccessKeyResponse{OK: true, Secret: secret})
		return
	}
	if len(parts) != 1 {
		http.NotFound(w, r)
		return
	}
	switch r.Method {
	case http.MethodGet:
		rec, e := s.service.GetAccessKey(r.Context(), name)
		if e != nil {
			writeJSONAny(w, http.StatusServiceUnavailable, adminAccessKeyResponse{Error: e.Error()})
			return
		}
		if rec == nil {
			writeJSONAny(w, http.StatusNotFound, adminAccessKeyResponse{Error: "access key not found"})
			return
		}
		writeJSONAny(w, http.StatusOK, adminAccessKeyResponse{OK: true, Record: safeAccessKey(*rec)})
	case http.MethodPost:
		var action struct {
			Action string `json:"action"`
		}
		_ = json.NewDecoder(r.Body).Decode(&action)
		switch action.Action {
		case "revoke":
			e := s.service.RevokeAccessKey(r.Context(), name)
			if e != nil {
				writeJSONAny(w, http.StatusBadRequest, adminAccessKeyResponse{Error: e.Error()})
				return
			}
			writeJSONAny(w, http.StatusOK, adminAccessKeyResponse{OK: true})
		case "rotate":
			secret, e := s.service.RotateAccessKey(r.Context(), name)
			if e != nil {
				writeJSONAny(w, http.StatusBadRequest, adminAccessKeyResponse{Error: e.Error()})
				return
			}
			writeJSONAny(w, http.StatusOK, adminAccessKeyResponse{OK: true, Secret: secret})
		default:
			writeJSONAny(w, http.StatusBadRequest, adminAccessKeyResponse{Error: "action must be revoke or rotate"})
		}
	default:
		writeMethodNotAllowed(w, http.MethodGet)
	}
}

func (s *Server) handleAdminMigrate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeMethodNotAllowed(w, http.MethodPost)
		return
	}
	if s.service == nil {
		writeJSONAny(w, http.StatusServiceUnavailable, adminAccessKeyResponse{Error: "admin service is not configured"})
		return
	}
	var in struct {
		KeysPath string `json:"keys_path"`
		DryRun   *bool  `json:"dry_run"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); err != nil {
		writeJSONAny(w, http.StatusBadRequest, adminAccessKeyResponse{Error: "invalid JSON"})
		return
	}
	dry := strings.HasSuffix(r.URL.Path, "/dry-run")
	if in.DryRun != nil {
		dry = *in.DryRun
	}
	if strings.TrimSpace(in.KeysPath) == "" {
		writeJSONAny(w, http.StatusBadRequest, adminAccessKeyResponse{Error: "keys_path is required"})
		return
	}
	// The request path is intentionally not passed to the filesystem layer.
	// Web migration is restricted to the trusted keys.file from onr.yaml.
	report, e := s.service.MigrateConfiguredAccessKeys(r.Context(), dry)
	if e != nil {
		writeJSONAny(w, http.StatusBadRequest, adminAccessKeyResponse{Error: e.Error(), Report: report})
		return
	}
	writeJSONAny(w, http.StatusOK, adminAccessKeyResponse{OK: true, Report: report})
}

// validateCandidate validates content as the DSL for provider by applying it into a temp copy
// of the config root and running dslconfig.ValidateProvidersPath.
// provider must be a valid normalised provider name. content must be non-empty.
// s must not be nil.
func (s *Server) validateCandidate(provider string, content string) (dslconfig.LoadResult, string, error) {
	name, err := normalizeProviderName(provider)
	if err != nil {
		return dslconfig.LoadResult{}, "", err
	}
	target, err := providersource.ResolveProviderTarget(s.providerSource, name)
	if err != nil {
		return dslconfig.LoadResult{}, "", err
	}

	tmpRoot, err := os.MkdirTemp("", "onr-admin-web-providers-*")
	if err != nil {
		return dslconfig.LoadResult{}, "", err
	}
	defer func() { _ = os.RemoveAll(tmpRoot) }()

	configRoot := sourceConfigRoot(s.providerSource)
	if err := copyDirectory(configRoot, tmpRoot); err != nil {
		return dslconfig.LoadResult{}, "", err
	}
	tmpSourcePath, err := mapSourcePathUnderTemp(tmpRoot, configRoot, s.providerSource.SourcePath)
	if err != nil {
		return dslconfig.LoadResult{}, "", err
	}
	tmpTargetPath, err := mapSourcePathUnderTemp(tmpRoot, configRoot, target.Path)
	if err != nil {
		return dslconfig.LoadResult{}, "", err
	}
	if s.providerSource.SourceIsFile && target.Path == s.providerSource.SourcePath {
		// #nosec G304 -- temp source path is derived from a trusted temp root and source layout.
		body, err := os.ReadFile(tmpSourcePath)
		if err != nil && !os.IsNotExist(err) {
			return dslconfig.LoadResult{}, "", err
		}
		updated, err := dslconfig.UpsertProviderBlock(tmpSourcePath, string(body), name, content)
		if err != nil {
			return dslconfig.LoadResult{}, "", err
		}
		if err := os.WriteFile(tmpSourcePath, []byte(updated), 0o600); err != nil {
			return dslconfig.LoadResult{}, "", err
		}
	} else {
		if err := os.MkdirAll(filepath.Dir(tmpTargetPath), 0o750); err != nil {
			return dslconfig.LoadResult{}, "", err
		}
		if err := os.WriteFile(tmpTargetPath, []byte(content), 0o600); err != nil {
			return dslconfig.LoadResult{}, "", err
		}
	}
	res, err := dslconfig.ValidateProvidersPath(tmpSourcePath)
	if err != nil {
		return dslconfig.LoadResult{}, "", err
	}
	return res, target.Path, nil
}

// normalizeProviderName lowercases and TrimSpace's raw, then validates it against
// providerNamePattern. Returns an error when empty or invalid.
func normalizeProviderName(raw string) (string, error) {
	name := strings.ToLower(strings.TrimSpace(raw))
	if name == "" {
		return "", errors.New("provider is empty")
	}
	if !providerNamePattern.MatchString(name) {
		return "", fmt.Errorf("invalid provider name %q", raw)
	}
	return name, nil
}

// decodeProviderRequest requires a non-nil server request with a non-nil body.
func decodeProviderRequest(r *http.Request) (providerRequest, error) {
	defer func() { _ = r.Body.Close() }()

	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var in providerRequest
	if err := dec.Decode(&in); err != nil {
		return providerRequest{}, err
	}
	name, err := normalizeProviderName(in.Provider)
	if err != nil {
		return providerRequest{}, err
	}
	in.Provider = name
	if strings.TrimSpace(in.Content) == "" {
		return providerRequest{}, errors.New("content is empty")
	}
	return in, nil
}

// decodeEditorRequest accepts empty content so live editing can report a clean
// state before the user has typed a full provider block.
func decodeEditorRequest(r *http.Request) (editorRequest, error) {
	defer func() { _ = r.Body.Close() }()

	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var in editorRequest
	if err := dec.Decode(&in); err != nil {
		return editorRequest{}, err
	}
	name, err := normalizeProviderName(in.Provider)
	if err != nil {
		return editorRequest{}, err
	}
	in.Provider = name
	return in, nil
}

func decodeEditorHoverRequest(r *http.Request) (editorHoverRequest, error) {
	defer func() { _ = r.Body.Close() }()

	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var in editorHoverRequest
	if err := dec.Decode(&in); err != nil {
		return editorHoverRequest{}, err
	}
	name, err := normalizeProviderName(in.Provider)
	if err != nil {
		return editorHoverRequest{}, err
	}
	in.Provider = name
	return in, nil
}

// editorDocumentURI returns the LSP document URI and target file path for provider.
// When the source is a merged file, the URI uses a synthetic per-provider path
// under a "providers/" subdirectory so the editor can distinguish documents.
// provider must be a valid normalised provider name.
// s must not be nil.
func (s *Server) editorDocumentURI(provider string) (string, string, error) {
	name, err := normalizeProviderName(provider)
	if err != nil {
		return "", "", err
	}
	target, err := providersource.ResolveProviderTarget(s.providerSource, name)
	if err != nil {
		return "", "", err
	}
	path := target.Path
	if s.providerSource.SourceIsFile && target.Path == s.providerSource.SourcePath {
		path = filepath.Join(filepath.Dir(s.providerSource.SourcePath), "providers", name+".conf")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", "", err
	}
	return fileURI(abs), target.Path, nil
}

// fileURI converts an absolute filesystem path to a file:// URI.
// path must be an absolute path; on Windows, backslashes are converted to forward slashes.
func fileURI(path string) string {
	return (&url.URL{Scheme: "file", Path: filepath.ToSlash(path)}).String()
}

// formatWarnings converts dslconfig.ValidationWarning values to their string representations.
// Returns nil when warnings is empty.
func formatWarnings(warnings []dslconfig.ValidationWarning) []string {
	if len(warnings) == 0 {
		return nil
	}
	out := make([]string, 0, len(warnings))
	for _, w := range warnings {
		out = append(out, w.String())
	}
	return out
}

// decodeTestRequest requires a non-nil server request with a non-nil body.
func decodeTestRequest(r *http.Request) (testRequest, error) {
	defer func() { _ = r.Body.Close() }()
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var in testRequest
	if err := dec.Decode(&in); err != nil {
		return testRequest{}, err
	}
	in.BaseURL = strings.TrimRight(strings.TrimSpace(in.BaseURL), "/")
	in.Path = strings.TrimSpace(in.Path)
	in.Authorization = strings.TrimSpace(in.Authorization)
	in.Provider = strings.ToLower(strings.TrimSpace(in.Provider))
	in.Payload = strings.TrimSpace(in.Payload)
	if in.BaseURL == "" {
		return testRequest{}, errors.New("base_url is empty")
	}
	u, err := url.Parse(in.BaseURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return testRequest{}, errors.New("base_url is invalid")
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme != "http" && scheme != "https" {
		return testRequest{}, errors.New("base_url scheme must be http or https")
	}
	if in.Path == "" || !strings.HasPrefix(in.Path, "/") {
		return testRequest{}, errors.New("path must start with /")
	}
	if in.Authorization == "" {
		return testRequest{}, errors.New("authorization is empty")
	}
	if in.Payload == "" {
		return testRequest{}, errors.New("payload is empty")
	}
	var tmp any
	if err := json.Unmarshal([]byte(in.Payload), &tmp); err != nil {
		return testRequest{}, errors.New("payload must be valid json")
	}
	return in, nil
}

// writeJSON requires a non-nil response writer from an HTTP handler.
func writeJSON(w http.ResponseWriter, status int, body providerResponse) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	_ = enc.Encode(body)
}

// writeJSONAny requires a non-nil response writer from an HTTP handler.
func writeJSONAny(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	_ = enc.Encode(body)
}

// writeMethodNotAllowed requires a non-nil response writer from an HTTP handler.
func writeMethodNotAllowed(w http.ResponseWriter, allowed string) {
	if strings.TrimSpace(allowed) != "" {
		w.Header().Set("Allow", allowed)
	}
	writeJSON(w, http.StatusMethodNotAllowed, providerResponse{OK: false, Error: "method not allowed"})
}

// writeTextAsset serves a static text asset with contentType for GET requests.
// Returns 405 for non-GET methods. w and r must be non-nil; body must be non-empty.
func writeTextAsset(w http.ResponseWriter, r *http.Request, contentType string, body string) {
	if r.Method != http.MethodGet {
		writeMethodNotAllowed(w, http.MethodGet)
		return
	}
	w.Header().Set("Content-Type", contentType)
	_, _ = io.WriteString(w, body)
}

// resolveProviderSourcePath returns override (TrimSpace'd) when non-empty; otherwise
// loads the config from cfgPath and delegates to cfgpkg.ResolveProviderDSLSource.
func resolveProviderSourcePath(cfgPath, override string) string {
	if path := strings.TrimSpace(override); path != "" {
		return path
	}
	cfg, _ := store.LoadConfigIfExists(strings.TrimSpace(cfgPath))
	path, _ := cfgpkg.ResolveProviderDSLSource(cfg)
	return path
}

// resolveDumpsDir returns the dumps directory from the config at cfgPath, or defaultDumpsDir.
// cfgPath is TrimSpace'd internally.
func resolveDumpsDir(cfgPath string) string {
	cfg, _ := store.LoadConfigIfExists(strings.TrimSpace(cfgPath))
	if cfg != nil && strings.TrimSpace(cfg.TrafficDump.Dir) != "" {
		return strings.TrimSpace(cfg.TrafficDump.Dir)
	}
	return defaultDumpsDir
}

// listProviders returns all provider names available from source, sorted alphabetically.
// Handles merged-file, directory, and read-only sources.
func listProviders(source providersource.Info) ([]string, error) {
	if strings.TrimSpace(source.EditablePath) == "" {
		if _, err := os.Stat(source.SourcePath); err != nil {
			if os.IsNotExist(err) {
				return []string{}, nil
			}
			return nil, err
		}
		res, err := dslconfig.ValidateProvidersPath(source.SourcePath)
		if err != nil {
			return nil, err
		}
		out := append([]string(nil), res.LoadedProviders...)
		sort.Strings(out)
		return out, nil
	}
	if source.EditableIsFile {
		// #nosec G304 -- editable provider source path is configured by the user.
		b, err := os.ReadFile(source.EditablePath)
		if err != nil {
			if os.IsNotExist(err) {
				return []string{}, nil
			}
			return nil, err
		}
		blocks, err := dslconfig.ListProviderBlocks(source.EditablePath, string(b))
		if err != nil {
			return nil, err
		}
		out := make([]string, 0, len(blocks))
		for _, block := range blocks {
			out = append(out, block.Name)
		}
		sort.Strings(out)
		return out, nil
	}
	return listProvidersInDir(source.EditablePath)
}

// listProvidersInDir returns all provider names from *.conf files in providersDir,
// sorted alphabetically. Returns an empty slice when the directory does not exist.
// providersDir must be non-empty.
func listProvidersInDir(providersDir string) ([]string, error) {
	entries, err := os.ReadDir(providersDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []string{}, nil
		}
		return nil, err
	}
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := strings.TrimSpace(entry.Name())
		if filepath.Ext(name) != ".conf" {
			continue
		}
		base := strings.TrimSuffix(name, ".conf")
		if base == "" {
			continue
		}
		path := filepath.Join(providersDir, name)
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		if _, ok, err := dslconfig.FindProviderNameOptional(path, string(b)); err != nil {
			return nil, err
		} else if !ok {
			continue
		}
		out = append(out, strings.ToLower(base))
	}
	sort.Strings(out)
	return out, nil
}

// readProviderContent reads the DSL content for provider from source.
// Returns (targetFilePath, content, error). For merged-file sources only the
// matching provider block is returned. provider must be a normalised provider name.
func readProviderContent(source providersource.Info, provider string) (string, []byte, error) {
	target, err := providersource.ResolveProviderTarget(source, provider)
	if err != nil {
		return "", nil, err
	}
	if source.SourceIsFile && target.Path == source.SourcePath {
		// #nosec G304 -- source path is configured by the user.
		b, err := os.ReadFile(source.SourcePath)
		if err != nil {
			return "", nil, err
		}
		block, ok, err := dslconfig.ExtractProviderBlockOptional(source.SourcePath, string(b), provider)
		if err != nil {
			return "", nil, err
		}
		if !ok {
			return "", nil, os.ErrNotExist
		}
		return source.SourcePath, []byte(block), nil
	}
	// #nosec G304 -- target path is resolved from configured source and provider name.
	b, err := os.ReadFile(target.Path)
	if err != nil {
		return "", nil, err
	}
	return target.Path, b, nil
}

// writeProviderContent writes content for provider into source atomically.
// For merged-file sources the provider block is upserted; for directory sources
// the per-provider file is written directly. provider must be a normalised provider name.
func writeProviderContent(source providersource.Info, provider string, content string) error {
	target, err := providersource.ResolveProviderTarget(source, provider)
	if err != nil {
		return err
	}
	if source.SourceIsFile && target.Path == source.SourcePath {
		if err := os.MkdirAll(filepath.Dir(source.SourcePath), 0o750); err != nil {
			return err
		}
		// #nosec G304 -- source path is configured by the user.
		b, err := os.ReadFile(source.SourcePath)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		updated, err := dslconfig.UpsertProviderBlock(source.SourcePath, string(b), provider, content)
		if err != nil {
			return err
		}
		return store.WriteAtomic(source.SourcePath, []byte(updated), false)
	}
	if err := os.MkdirAll(filepath.Dir(target.Path), 0o750); err != nil {
		return err
	}
	return store.WriteAtomic(target.Path, []byte(content), false)
}

// mapSourcePathUnderTemp computes the corresponding path inside tmpRoot for path relative to configRoot.
// All three arguments must be absolute paths. Returns an error when path is not under configRoot.
func mapSourcePathUnderTemp(tmpRoot string, configRoot string, path string) (string, error) {
	rel, err := filepath.Rel(configRoot, path)
	if err != nil {
		return "", err
	}
	return filepath.Join(tmpRoot, rel), nil
}

// sourceConfigRoot returns the directory containing the provider source file (Dir of SourcePath).
func sourceConfigRoot(source providersource.Info) string {
	return filepath.Dir(source.SourcePath)
}

// copyDirectory recursively copies all files from src to dst, preserving permissions.
// Symlinks are not supported (returns an error). Skips non-existent src without error.
// src and dst must be absolute paths.
func copyDirectory(src, dst string) error {
	if err := os.MkdirAll(dst, 0o750); err != nil {
		return err
	}

	info, err := os.Stat(src)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("providers dir %q is not directory", src)
	}

	return filepath.WalkDir(src, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink is not supported: %s", path)
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o750)
		}
		// #nosec G304 -- path is discovered by filepath.WalkDir under trusted providers dir.
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		mode := os.FileMode(0o600)
		if fi, err := d.Info(); err == nil {
			if p := fi.Mode().Perm(); p != 0 {
				mode = p
			}
		}
		return os.WriteFile(target, b, mode)
	})
}

// readBodyLimit requires a non-nil reader and returns whether the body was truncated.
func readBodyLimit(rc io.Reader, limit int64) ([]byte, bool, error) {
	r := io.LimitReader(rc, limit+1)
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, false, err
	}
	if int64(len(b)) > limit {
		return b[:limit], true, nil
	}
	return b, false, nil
}

// resolveDefaultAPIBaseURL returns the default API base URL from the ONR_ADMIN_WEB_CURL_API_BASE_URL
// environment variable (trailing "/" stripped), or defaultAPIBaseURL when unset.
func resolveDefaultAPIBaseURL() string {
	if v := strings.TrimSpace(os.Getenv(envAPIBaseURL)); v != "" {
		return strings.TrimRight(v, "/")
	}
	return defaultAPIBaseURL
}

// resolveListenAddress returns override (TrimSpace'd) when non-empty, then falls back to
// the ONR_ADMIN_WEB_LISTEN environment variable, then defaultListen.
func resolveListenAddress(override string) string {
	if v := strings.TrimSpace(override); v != "" {
		return v
	}
	if v := strings.TrimSpace(os.Getenv(envListen)); v != "" {
		return v
	}
	return defaultListen
}

// renderIndexHTML injects defaultBaseURL (HTML-escaped, trailing "/" stripped) into the
// embedded index.html template by replacing the __ONR_ADMIN_WEB_CURL_API_BASE_URL__ placeholder.
// defaultBaseURL is TrimSpace'd; falls back to defaultAPIBaseURL when empty.
func renderIndexHTML(defaultBaseURL string) string {
	base := strings.TrimSpace(defaultBaseURL)
	if base == "" {
		base = defaultAPIBaseURL
	}
	base = strings.TrimRight(base, "/")
	return strings.ReplaceAll(
		indexHTML,
		"__ONR_ADMIN_WEB_CURL_API_BASE_URL__",
		html.EscapeString(base),
	)
}
