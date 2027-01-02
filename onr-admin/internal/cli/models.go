package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/r9s-ai/open-next-router/onr-admin/internal/store"
	"github.com/r9s-ai/open-next-router/onr-core/pkg/dslconfig"
	"github.com/r9s-ai/open-next-router/onr-core/pkg/dslmeta"
	"github.com/r9s-ai/open-next-router/onr-core/pkg/keystore"
	"github.com/r9s-ai/open-next-router/onr-core/pkg/modelsquery"
	"github.com/r9s-ai/open-next-router/onr-core/pkg/oauthclient"
	"github.com/spf13/cobra"
)

// newModelsCmd returns a non-nil models command.
func newModelsCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "models",
		Short: "Query upstream models via providers DSL",
	}
	cmd.AddCommand(newModelsGetCmd())
	return cmd
}

type modelsGetOptions struct {
	cfgPath      string
	keysPath     string
	providersDir string

	provider     string
	providersCSV string
	allProviders bool
	failFast     bool

	api         string
	stream      bool
	upstreamKey string
	baseURLOv   string
	debug       bool
}

// newModelsGetCmd returns a non-nil models get command.
func newModelsGetCmd() *cobra.Command {
	opts := modelsGetOptions{
		cfgPath: "onr.yaml",
		api:     "chat.completions",
	}
	cmd := &cobra.Command{
		Use:   "get",
		Short: "Fetch model ids for one or more providers",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runModelsGetWithOptions(opts)
		},
	}
	fs := cmd.Flags()
	fs.StringVar(&opts.cfgPath, "config", "onr.yaml", "config yaml path")
	fs.StringVar(&opts.keysPath, "keys", "", "keys.yaml path")
	fs.StringVar(&opts.providersDir, "providers-dir", "", "providers dir path")
	fs.StringVarP(&opts.provider, "provider", "p", "", "provider name")
	fs.StringVar(&opts.providersCSV, "providers", "", "providers list for batch mode, comma separated")
	fs.BoolVar(&opts.allProviders, "all", false, "query all providers in DSL registry")
	fs.BoolVar(&opts.failFast, "fail-fast", false, "stop on first error in batch mode")
	fs.StringVar(&opts.api, "api", "chat.completions", "api name for DSL auth/match selection")
	fs.BoolVar(&opts.stream, "stream", false, "stream flag for DSL auth/match selection")
	fs.StringVar(&opts.upstreamKey, "upstream-key", "", "upstream api key")
	fs.StringVar(&opts.upstreamKey, "uk", "", "upstream api key")
	fs.StringVar(&opts.baseURLOv, "base-url", "", "override base url")
	fs.BoolVar(&opts.debug, "debug", false, "print upstream raw response body")
	return cmd
}

// runModelsGetWithOptions executes the models get command using the parsed options.
// All string fields in opts are TrimSpace'd internally; raw values are accepted.
func runModelsGetWithOptions(opts modelsGetOptions) error {
	if err := validateModelsGetFlags(opts); err != nil {
		return err
	}
	cfg, _ := store.LoadConfigIfExists(strings.TrimSpace(opts.cfgPath))
	keysPath, _ := store.ResolveDataPaths(cfg, opts.keysPath, "")
	providersDir := resolveProviderSourcePath(cfg, opts.providersDir)

	reg, _, err := loadRegistryFromProviderSource(providersDir)
	if err != nil {
		return fmt.Errorf("load providers %s failed: %w", providersDir, err)
	}
	targets, err := resolveTargetProviders(reg, opts.provider, opts.providersCSV, opts.allProviders)
	if err != nil {
		return err
	}
	api := strings.TrimSpace(opts.api)
	if api == "" {
		api = "chat.completions"
	}

	var ks *keystore.Store
	needKeyLookup := strings.TrimSpace(opts.upstreamKey) == "" || strings.TrimSpace(opts.baseURLOv) == ""
	if needKeyLookup {
		loaded, loadErr := keystore.Load(strings.TrimSpace(keysPath))
		if loadErr != nil {
			if strings.TrimSpace(opts.upstreamKey) == "" {
				return fmt.Errorf("load keys.yaml failed: %w", loadErr)
			}
		} else {
			ks = loaded
		}
	}

	var debugOut io.Writer
	if opts.debug {
		debugOut = os.Stdout
	}
	oauth := oauthclient.New(nil, false, "")

	success := 0
	fail := 0
	for _, p := range targets {
		pf, ok := reg.GetProvider(p)
		if !ok {
			fail++
			fmt.Printf("provider=%s error=%q\n", p, "provider not found in registry")
			if opts.failFast {
				return fmt.Errorf("provider %q not found in %s", p, providersDir)
			}
			continue
		}

		keyCfg, metaErr := resolveProviderKeyConfig(ks, p, strings.TrimSpace(opts.upstreamKey), strings.TrimSpace(opts.baseURLOv))
		if metaErr != nil {
			fail++
			fmt.Printf("provider=%s error=%q\n", p, metaErr.Error())
			if opts.failFast {
				return metaErr
			}
			continue
		}
		meta := dslmeta.Meta{
			API:                 api,
			IsStream:            opts.stream,
			APIKey:              keyCfg.APIKey,
			CredentialFile:      keyCfg.CredentialFile,
			CredentialProjectID: keyCfg.CredentialProjectID,
			ChannelLocation:     keyCfg.Location,
			AWSAccessKeyID:      keyCfg.AWSAccessKeyID,
			AWSSecretAccessKey:  keyCfg.AWSSecretAccessKey,
			AWSSessionToken:     keyCfg.AWSSessionToken,
			AWSRegion:           keyCfg.AWSRegion,
		}

		if err := prepareOAuthForModels(oauth, p, &pf, &meta); err != nil {
			fail++
			fmt.Printf("provider=%s error=%q\n", p, err.Error())
			if opts.failFast {
				return err
			}
			continue
		}

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		result, qerr := modelsquery.Query(ctx, modelsquery.Params{
			Provider:           p,
			File:               pf,
			Meta:               &meta,
			BaseURL:            keyCfg.BaseURL,
			APIKey:             keyCfg.APIKey,
			AWSAccessKeyID:     keyCfg.AWSAccessKeyID,
			AWSSecretAccessKey: keyCfg.AWSSecretAccessKey,
			AWSSessionToken:    keyCfg.AWSSessionToken,
			AWSRegion:          keyCfg.AWSRegion,
			DebugOut:           debugOut,
		})
		cancel()
		if qerr != nil {
			fail++
			fmt.Printf("provider=%s error=%q\n", p, qerr.Error())
			if opts.failFast {
				return qerr
			}
			continue
		}

		success++
		printModelIDs(*result, len(targets) > 1)
	}
	if len(targets) > 1 {
		fmt.Printf("summary total=%d success=%d failed=%d\n", len(targets), success, fail)
	}
	if fail > 0 {
		return fmt.Errorf("batch query completed with %d failure(s)", fail)
	}
	return nil
}

// providerKeyConfig holds resolved authentication credentials for a provider.
// All string fields are already TrimSpace'd by the time they are set.
type providerKeyConfig struct {
	APIKey              string
	BaseURL             string
	CredentialFile      string
	CredentialProjectID string
	Location            string
	AWSAccessKeyID      string
	AWSSecretAccessKey  string
	AWSSessionToken     string
	AWSRegion           string
}

// resolveProviderKeyConfig builds a providerKeyConfig for the given provider by merging
// the explicit keyIn and baseURLIn overrides with values from ks.
// ks may be nil (only explicit overrides are returned).
// keyIn and baseURLIn are TrimSpace'd internally; raw values are accepted.
func resolveProviderKeyConfig(ks *keystore.Store, provider, keyIn, baseURLIn string) (providerKeyConfig, error) {
	out := providerKeyConfig{
		APIKey:  strings.TrimSpace(keyIn),
		BaseURL: strings.TrimSpace(baseURLIn),
	}
	if ks == nil {
		return out, nil
	}
	next, found := ks.NextKey(provider)
	if !found {
		return out, nil
	}
	if out.APIKey == "" {
		out.APIKey = strings.TrimSpace(next.Value)
	}
	if out.BaseURL == "" {
		out.BaseURL = strings.TrimSpace(next.BaseURLOverride)
	}
	out.CredentialFile = strings.TrimSpace(next.CredentialFile)
	out.Location = strings.TrimSpace(next.Location)
	out.AWSAccessKeyID = strings.TrimSpace(next.AWSAccessKeyID)
	out.AWSSecretAccessKey = strings.TrimSpace(next.AWSSecretAccessKey)
	out.AWSSessionToken = strings.TrimSpace(next.AWSSessionToken)
	out.AWSRegion = strings.TrimSpace(next.AWSRegion)
	if out.CredentialFile != "" {
		if out.Location == "" {
			out.Location = "global"
		}
		projectID, err := credentialProjectIDFromFile(out.CredentialFile)
		if err != nil {
			return providerKeyConfig{}, err
		}
		out.CredentialProjectID = projectID
	}
	return out, nil
}

// credentialProjectIDFromFile reads a Google service-account JSON credential file at path
// and returns the project_id field. path is TrimSpace'd internally.
// Returns ("", nil) when path is empty after trimming.
// Returns an error when the file cannot be read or project_id is missing.
func credentialProjectIDFromFile(path string) (string, error) {
	p := strings.TrimSpace(path)
	if p == "" {
		return "", nil
	}
	// #nosec G304 -- path is provided by trusted keys.yaml.
	raw, err := os.ReadFile(p)
	if err != nil {
		return "", fmt.Errorf("read credential file: %w", err)
	}
	var payload struct {
		ProjectID string `json:"project_id"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return "", fmt.Errorf("parse credential file: %w", err)
	}
	projectID := strings.TrimSpace(payload.ProjectID)
	if projectID == "" {
		return "", errors.New("credential file missing project_id")
	}
	return projectID, nil
}

// prepareOAuthForModels requires non-nil client, provider file, and meta.
func prepareOAuthForModels(client *oauthclient.Client, provider string, pf *dslconfig.ProviderFile, meta *dslmeta.Meta) error {
	phase, ok := pf.Headers.Effective(meta)
	if !ok {
		return nil
	}
	resolved, ok := phase.OAuth.Resolve(meta)
	if !ok {
		return nil
	}
	cacheKey := buildOAuthCacheKey(provider, resolved.CacheIdentity(), meta.APIKey)
	tok, err := client.GetToken(context.Background(), oauthclient.AcquireInput{
		CacheKey:                     cacheKey,
		Mode:                         resolved.Mode,
		TokenURL:                     resolved.TokenURL,
		Method:                       resolved.Method,
		ContentType:                  resolved.ContentType,
		Form:                         resolved.Form,
		ServiceAccountCredentialFile: resolved.ServiceAccountCredentialFile,
		ServiceAccountCredentialJSON: resolved.ServiceAccountCredentialJSON,
		ServiceAccountScope:          resolved.Scope,
		BasicAuthUsername:            resolved.BasicAuthUsername,
		BasicAuthPassword:            resolved.BasicAuthPassword,
		TokenPath:                    resolved.TokenPath,
		ExpiresInPath:                resolved.ExpiresInPath,
		TokenTypePath:                resolved.TokenTypePath,
		Timeout:                      time.Duration(resolved.TimeoutMs) * time.Millisecond,
		RefreshSkew:                  time.Duration(resolved.RefreshSkewSec) * time.Second,
		FallbackTTL:                  time.Duration(resolved.FallbackTTLSec) * time.Second,
	})
	if err != nil {
		return err
	}
	meta.OAuthAccessToken = strings.TrimSpace(tok.AccessToken)
	return nil
}

// buildOAuthCacheKey constructs a stable cache key for an OAuth token.
// provider is lowercased and TrimSpace'd; identity and apiKey are TrimSpace'd; apiKey is hashed.
func buildOAuthCacheKey(provider, identity, apiKey string) string {
	p := strings.ToLower(strings.TrimSpace(provider))
	id := strings.TrimSpace(identity)
	hash := sha256.Sum256([]byte(strings.TrimSpace(apiKey)))
	return p + "|" + id + "|" + hex.EncodeToString(hash[:])
}

// printModelIDs prints model IDs from result to stdout sorted alphabetically.
// When withProviderPrefix is true each line is prefixed with "provider=<name>".
func printModelIDs(result modelsquery.Result, withProviderPrefix bool) {
	ids := append([]string(nil), result.IDs...)
	sort.Strings(ids)
	if withProviderPrefix {
		for _, id := range ids {
			fmt.Printf("provider=%s id=%s\n", result.Provider, id)
		}
		if len(ids) == 0 {
			fmt.Printf("provider=%s id=<none>\n", result.Provider)
		}
		return
	}
	for _, id := range ids {
		fmt.Println(id)
	}
}

// validateModelsGetFlags checks that exactly one of --provider, --providers, or --all is set.
func validateModelsGetFlags(opts modelsGetOptions) error {
	count := 0
	if strings.TrimSpace(opts.provider) != "" {
		count++
	}
	if strings.TrimSpace(opts.providersCSV) != "" {
		count++
	}
	if opts.allProviders {
		count++
	}
	if count == 0 {
		return errors.New("missing provider: use --provider/-p, --providers or --all")
	}
	if count > 1 {
		return errors.New("provider flags are mutually exclusive: use only one of --provider/-p, --providers, --all")
	}
	return nil
}
