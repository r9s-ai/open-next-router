package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/r9s-ai/open-next-router/onr-admin/internal/store"
	"github.com/r9s-ai/open-next-router/onr-core/pkg/pricing"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

// newPricingCmd returns a non-nil pricing command.
func newPricingCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "pricing",
		Short: "Sync model pricing into price.yaml",
	}
	cmd.AddCommand(newPricingSyncCmd(), newPricingProvidersCmd())
	return cmd
}

type pricingSyncOptions struct {
	cfgPath      string
	outPath      string
	url          string
	backup       bool
	provider     string
	providersCSV string
	modelsCSV    string
}

type pricingProvidersOptions struct {
	url    string
	search string
}

// newPricingSyncCmd returns a non-nil pricing sync command.
func newPricingSyncCmd() *cobra.Command {
	opts := pricingSyncOptions{
		cfgPath: "onr.yaml",
		outPath: "./price.yaml",
		url:     pricing.DefaultCatalogURL,
		backup:  true,
	}
	cmd := &cobra.Command{
		Use:   "sync",
		Short: "Fetch from models.dev and write price.yaml",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runPricingSyncWithOptions(opts)
		},
	}
	fs := cmd.Flags()
	fs.StringVar(&opts.cfgPath, "config", "onr.yaml", "config yaml path")
	fs.StringVar(&opts.outPath, "out", "./price.yaml", "output price yaml path")
	fs.StringVar(&opts.url, "url", pricing.DefaultCatalogURL, "catalog url")
	fs.BoolVar(&opts.backup, "backup", true, "backup old price file before overwrite")
	fs.StringVarP(&opts.provider, "provider", "p", "", "provider name")
	fs.StringVar(&opts.providersCSV, "providers", "", "providers list, comma separated")
	fs.StringVar(&opts.modelsCSV, "models", "", "models list, comma separated")
	return cmd
}

// runPricingSyncWithOptions executes the pricing sync command using the parsed options.
// Fetches model pricing from the catalog URL and writes a price.yaml file.
// All string fields in opts are TrimSpace'd internally; raw values are accepted.
func runPricingSyncWithOptions(opts pricingSyncOptions) error {
	providers, err := resolvePricingSyncProviders(opts)
	if err != nil {
		return err
	}
	models := parseCSVList(opts.modelsCSV)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	fetch, err := pricing.FetchCatalog(ctx, &http.Client{Timeout: 20 * time.Second}, strings.TrimSpace(opts.url))
	if err != nil {
		return err
	}

	allPrices := make([]pricing.ModelPrice, 0, 64)
	usedProviders := make([]string, 0, len(providers))
	skippedProviders := 0
	for _, provider := range providers {
		if _, ok := fetch.Catalog.ResolveProviderID(provider); !ok {
			skippedProviders++
			_, _ = fmt.Fprintf(os.Stdout, "skip provider=%s reason=not_found_in_models_dev\n", provider)
			continue
		}
		prices, resolvedProvider, xerr := fetch.Catalog.ExtractPrices(provider, models)
		if xerr != nil {
			return xerr
		}
		usedProviders = append(usedProviders, resolvedProvider)
		allPrices = append(allPrices, prices...)
	}
	if len(allPrices) == 0 {
		return fmt.Errorf("no provider matched models.dev (skipped=%d)", skippedProviders)
	}
	sort.Slice(allPrices, func(i, j int) bool {
		if allPrices[i].Provider != allPrices[j].Provider {
			return allPrices[i].Provider < allPrices[j].Provider
		}
		return allPrices[i].Model < allPrices[j].Model
	})

	priceFile := pricing.BuildPriceFile(fetch, usedProviders, allPrices)
	data, err := yaml.Marshal(&priceFile)
	if err != nil {
		return fmt.Errorf("encode price yaml failed: %w", err)
	}
	if err := store.WriteAtomic(strings.TrimSpace(opts.outPath), data, opts.backup); err != nil {
		return err
	}

	_, _ = fmt.Fprintf(os.Stdout, "pricing synced: providers=%d models=%d out=%s fetched_at=%s\n",
		len(priceFile.Source.Providers),
		len(priceFile.Entries),
		strings.TrimSpace(opts.outPath),
		priceFile.Source.FetchedAt,
	)
	return nil
}

// resolvePricingSyncProviders determines the target provider list from explicit flags or,
// if none are set, from the DSL registry discovered via opts.cfgPath/opts.providersDir.
func resolvePricingSyncProviders(opts pricingSyncOptions) ([]string, error) {
	if providers, err := parseProviderTargets(opts.provider, opts.providersCSV); err == nil && len(providers) > 0 {
		return providers, nil
	}
	cfg, _ := store.LoadConfigIfExists(strings.TrimSpace(opts.cfgPath))
	providersDir := resolveProviderSourcePath(cfg, "")
	reg, _, err := loadRegistryFromProviderSource(providersDir)
	if err != nil {
		return nil, fmt.Errorf("load providers %s failed: %w", providersDir, err)
	}
	providers := reg.ListProviderNames()
	if len(providers) == 0 {
		return nil, errors.New("missing provider: use --provider/-p, --providers, or configure providers in onr.yaml")
	}
	return providers, nil
}

// newPricingProvidersCmd returns a non-nil pricing providers command.
func newPricingProvidersCmd() *cobra.Command {
	opts := pricingProvidersOptions{
		url: pricing.DefaultCatalogURL,
	}
	cmd := &cobra.Command{
		Use:   "providers",
		Short: "List providers from models.dev",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runPricingProvidersWithOptions(opts)
		},
	}
	fs := cmd.Flags()
	fs.StringVar(&opts.url, "url", pricing.DefaultCatalogURL, "catalog url")
	fs.StringVar(&opts.search, "search", "", "keyword filter for provider id/name")
	return cmd
}

// runPricingProvidersWithOptions lists providers from the models.dev catalog,
// optionally filtered by the search keyword in opts.search.
func runPricingProvidersWithOptions(opts pricingProvidersOptions) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	fetch, err := pricing.FetchCatalog(ctx, &http.Client{Timeout: 20 * time.Second}, strings.TrimSpace(opts.url))
	if err != nil {
		return err
	}
	rows := buildProviderRows(fetch.Catalog, strings.TrimSpace(opts.search))
	if len(rows) == 0 {
		_, _ = fmt.Fprintln(os.Stdout, "no providers matched")
		return nil
	}
	for _, row := range rows {
		_, _ = fmt.Fprintln(os.Stdout, row)
	}
	_, _ = fmt.Fprintf(os.Stdout, "total=%d fetched_at=%s\n", len(rows), fetch.FetchedAt.Format(time.RFC3339))
	return nil
}

// buildProviderRows converts catalog entries to display rows sorted by provider ID,
// filtered by search when non-empty (case-insensitive substring match against ID and name).
// search is TrimSpace'd internally.
func buildProviderRows(catalog pricing.Catalog, search string) []string {
	keys := make([]string, 0, len(catalog.Providers))
	for providerID := range catalog.Providers {
		keys = append(keys, providerID)
	}
	sort.Strings(keys)

	needle := strings.ToLower(strings.TrimSpace(search))
	rows := make([]string, 0, len(keys))
	for _, providerID := range keys {
		p := catalog.Providers[providerID]
		name := strings.TrimSpace(p.Name)
		if needle != "" {
			idText := strings.ToLower(strings.TrimSpace(providerID))
			nameText := strings.ToLower(name)
			if !strings.Contains(idText, needle) && !strings.Contains(nameText, needle) {
				continue
			}
		}
		if name == "" {
			name = "-"
		}
		rows = append(rows, fmt.Sprintf("provider=%s name=%q models=%d", providerID, name, len(p.Models)))
	}
	return rows
}

// parseProviderTargets parses provider targets from either a single provider name or a CSV list.
// provider and providersCSV are TrimSpace'd internally. Returns an error when both are empty.
func parseProviderTargets(provider, providersCSV string) ([]string, error) {
	p := strings.TrimSpace(provider)
	if p != "" {
		return []string{strings.ToLower(p)}, nil
	}
	parts := parseCSVList(providersCSV)
	if len(parts) == 0 {
		return nil, errors.New("missing provider: use --provider/-p or --providers")
	}
	out := make([]string, 0, len(parts))
	seen := map[string]struct{}{}
	for _, item := range parts {
		name := strings.ToLower(strings.TrimSpace(item))
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	sort.Strings(out)
	return out, nil
}

// parseCSVList splits in on commas, semicolons, and whitespace, trims each element,
// and returns the non-empty results. in is TrimSpace'd; returns nil when empty.
func parseCSVList(in string) []string {
	raw := strings.TrimSpace(in)
	if raw == "" {
		return nil
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n'
	})
	out := make([]string, 0, len(parts))
	for _, item := range parts {
		v := strings.TrimSpace(item)
		if v == "" {
			continue
		}
		out = append(out, v)
	}
	return out
}
