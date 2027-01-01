package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/r9s-ai/open-next-router/onr-core/pkg/dslconfig"
	"github.com/r9s-ai/open-next-router/pkg/config"
)

var errUnexpectedPositionalArgs = errors.New("unexpected positional arguments")

// run is the main entry point for onr-pack. It parses args, runs the requested
// command, and returns the exit code. stdout and stderr must be non-nil.
func run(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "version" {
		_, _ = fmt.Fprintln(stdout, detectVersion())
		return 0
	}
	opts := defaultPackOptions()
	fs := newPackFlagSet("onr-pack", stderr)
	addSourceFlags(fs, &opts)
	addOutputFlags(fs, &opts)
	fs.SetOutput(stderr)
	fs.BoolVar(&opts.versionOnly, "version", false, "print version and exit")
	fs.BoolVar(&opts.checkOnly, "check-only", false, "validate provider DSL only; do not write bundled output")
	addCheckFlags(fs, &opts)
	fs.Usage = func() {
		printRootUsage(stderr)
		fs.PrintDefaults()
	}
	if len(args) > 0 && (args[0] == "help" || args[0] == "-h" || args[0] == "--help") {
		printRootUsage(stdout)
		fs.SetOutput(stdout)
		fs.PrintDefaults()
		return 0
	}
	if err := parseFlagSet(fs, args); err != nil {
		return errCodeForFlagParse(err)
	}
	if opts.versionOnly {
		_, _ = fmt.Fprintln(stdout, detectVersion())
		return 0
	}
	if err := rejectPositionalArgs(fs, stderr); err != nil {
		return errCodeForFlagParse(err)
	}
	return executePack(opts, stdout, stderr)
}

// executePack validates, optionally checks, and bundles the provider DSL described by opts.
// Returns 0 on success, 1 on error, 2 on argument error. stdout and stderr must be non-nil.
func executePack(opts packOptions, stdout, stderr io.Writer) int {
	sourcePath := resolveProviderSource(opts)

	res, err := dslconfig.ValidateProvidersPath(sourcePath)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "error: validate providers failed: "+err.Error())
		return 1
	}
	for _, w := range res.Warnings {
		_, _ = fmt.Fprintln(stdout, "warn: "+w.String())
	}
	if err := runExtraChecks(sourcePath, opts.checks); err != nil {
		_, _ = fmt.Fprintln(stderr, "error: extra checks failed")
		_, _ = fmt.Fprintln(stderr, err.Error())
		return 1
	}
	if opts.checkOnly {
		_, _ = fmt.Fprintf(stdout, "validate providers: source=%s providers=%d\n", sourcePath, len(res.LoadedProviders))
		return 0
	}

	outputPath := strings.TrimSpace(opts.outPath)
	if outputPath == "" {
		_, _ = fmt.Fprintln(stderr, "error: output path is empty")
		return 1
	}
	if samePath(sourcePath, outputPath) {
		_, _ = fmt.Fprintln(stderr, "error: output path must differ from provider source path")
		return 1
	}

	content, err := dslconfig.BundleProvidersPath(sourcePath)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "error: bundle providers failed: "+err.Error())
		return 1
	}
	if err := os.MkdirAll(filepath.Dir(outputPath), 0o755); err != nil {
		_, _ = fmt.Fprintln(stderr, "error: create output dir failed: "+err.Error())
		return 1
	}
	if err := os.WriteFile(outputPath, []byte(content), 0o644); err != nil {
		_, _ = fmt.Fprintln(stderr, "error: write bundle failed: "+err.Error())
		return 1
	}
	if err := validateBundledOutput(content); err != nil {
		_ = os.Remove(outputPath)
		_, _ = fmt.Fprintln(stderr, "error: validate bundled file failed: "+err.Error())
		return 1
	}

	_, _ = fmt.Fprintf(stdout, "bundled providers: source=%s output=%s providers=%d\n", sourcePath, outputPath, len(res.LoadedProviders))
	return 0
}

type packOptions struct {
	providersPath string
	outPath       string
	checkOnly     bool
	versionOnly   bool
	checks        checkList
}

// defaultPackOptions returns a packOptions with production defaults applied.
func defaultPackOptions() packOptions {
	return packOptions{
		outPath: "providers.conf",
	}
}

// newPackFlagSet returns a new FlagSet named name that writes usage output to output.
// output must be non-nil.
func newPackFlagSet(name string, output io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(output)
	return fs
}

// addSourceFlags registers the --providers flag on fs. fs and opts must be non-nil.
func addSourceFlags(fs *flag.FlagSet, opts *packOptions) {
	fs.StringVar(&opts.providersPath, "providers", opts.providersPath, "provider DSL source path (dir or merged file)")
}

// addOutputFlags registers the --out/-o flags on fs. fs and opts must be non-nil.
func addOutputFlags(fs *flag.FlagSet, opts *packOptions) {
	fs.StringVar(&opts.outPath, "out", opts.outPath, "output bundled providers file")
	fs.StringVar(&opts.outPath, "o", opts.outPath, "output bundled providers file (alias of --out)")
}

// addCheckFlags registers the --check flag on fs. fs and opts must be non-nil.
func addCheckFlags(fs *flag.FlagSet, opts *packOptions) {
	fs.Var(&opts.checks, "check", "run extra named check after DSL validation; repeat or comma-separate values (known: required-usage, all)")
}

// parseFlagSet parses args into fs and returns any parse error. fs must be non-nil.
func parseFlagSet(fs *flag.FlagSet, args []string) error {
	return fs.Parse(args)
}

// rejectPositionalArgs returns an error when fs has any remaining positional arguments,
// printing an error message to stderr. fs must be non-nil after Parse; stderr must be non-nil.
func rejectPositionalArgs(fs *flag.FlagSet, stderr io.Writer) error {
	if fs.NArg() == 0 {
		return nil
	}
	_, _ = fmt.Fprintln(stderr, "error: unexpected positional arguments")
	return errUnexpectedPositionalArgs
}

// errCodeForFlagParse converts a flag-parse error into an exit code:
// returns 0 for flag.ErrHelp (help requested), 2 for all other errors.
func errCodeForFlagParse(err error) int {
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	return 2
}

// printRootUsage writes the top-level usage string for onr-pack to w. w must be non-nil.
func printRootUsage(w io.Writer) {
	_, _ = fmt.Fprint(w, `Usage:
  onr-pack [--providers PATH] [--out FILE] [--check-only] [--check CHECK]
  onr-pack version

Examples:
  onr-pack --providers ./config/onr.conf --out ./dist/providers.conf
  onr-pack --providers ./config/onr.conf --check-only
  onr-pack --providers ./config/onr.conf --check-only --check required-usage
  onr-pack version

Flags:
`)
}

// detectVersion returns the build version from debug.ReadBuildInfo:
// uses Main.Version when set and not "(devel)", falls back to the vcs.revision build setting,
// and returns "unknown" when no version information is available.
func detectVersion() string {
	bi, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}

	if bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return bi.Main.Version
	}

	for _, setting := range bi.Settings {
		if setting.Key == "vcs.revision" && setting.Value != "" {
			if len(setting.Value) > 12 {
				return "devel+" + setting.Value[:12]
			}
			return "devel+" + setting.Value
		}
	}

	if bi.Main.Version != "" {
		return bi.Main.Version
	}
	return "unknown"
}

// resolveProviderSource returns opts.providersPath when non-empty (TrimSpace'd),
// otherwise falls back to config.ResolveProviderDSLSource with a nil config.
func resolveProviderSource(opts packOptions) string {
	if v := strings.TrimSpace(opts.providersPath); v != "" {
		return v
	}
	path, _ := config.ResolveProviderDSLSource(nil)
	return path
}

// samePath reports whether a and b refer to the same filesystem path after filepath.Clean.
// Returns false when either is empty after TrimSpace.
func samePath(a string, b string) bool {
	if strings.TrimSpace(a) == "" || strings.TrimSpace(b) == "" {
		return false
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// validateBundledOutput writes content to a temp file and validates it as a providers DSL file,
// cleaning up the temp directory regardless of outcome.
func validateBundledOutput(content string) error {
	dir, err := os.MkdirTemp("", "onr-pack-validate-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()

	path := filepath.Join(dir, "providers.conf")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		return err
	}
	_, err = dslconfig.ValidateProvidersFile(path)
	return err
}
