package cli

import (
	"strings"

	"github.com/r9s-ai/open-next-router/onr-core/pkg/dslconfig"
	cfgpkg "github.com/r9s-ai/open-next-router/pkg/config"
)

// resolveProviderSourcePath returns override (TrimSpace'd) when non-empty; otherwise
// falls back to the provider DSL source path from cfg. cfg may be nil (returns "").
func resolveProviderSourcePath(cfg *cfgpkg.Config, override string) string {
	if v := strings.TrimSpace(override); v != "" {
		return v
	}
	path, _ := cfgpkg.ResolveProviderDSLSource(cfg)
	return path
}

// loadRegistryFromProviderSource creates a new DSL registry and loads providers from path
// (TrimSpace'd internally). Returns the loaded registry, the load result, and any error.
func loadRegistryFromProviderSource(path string) (*dslconfig.Registry, dslconfig.LoadResult, error) {
	reg := dslconfig.NewRegistry()
	res, err := reg.ReloadFromPath(strings.TrimSpace(path))
	if err != nil {
		return nil, dslconfig.LoadResult{}, err
	}
	return reg, res, nil
}
