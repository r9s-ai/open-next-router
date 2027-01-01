package cli

import (
	"os"
	"strings"

	"github.com/r9s-ai/open-next-router/onr-admin/internal/tui"
	"github.com/spf13/cobra"
)

// Run executes the onr-admin root command with the given argument slice (os.Args[1:]).
// When args has a single element that starts with "-" (and is not -h/--help), "tui" is
// prepended for backward compatibility.
func Run(args []string) error {
	root := newRootCmd()
	if len(args) > 0 && strings.HasPrefix(args[0], "-") && args[0] != "-h" && args[0] != "--help" {
		// Backward compatibility: if only flags are provided, default to `tui`.
		args = append([]string{"tui"}, args...)
	}
	root.SetArgs(args)
	return root.Execute()
}

// newRootCmd returns a non-nil root command.
func newRootCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:           "onr-admin",
		Short:         "ONR admin CLI",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	cmd.AddCommand(
		newAccessKeyCmd(),
		newTokenCmd(),
		newOAuthCmd(),
		newCryptoCmd(),
		newValidateCmd(),
		newBalanceCmd(),
		newModelsCmd(),
		newPricingCmd(),
		newUpdateCmd(),
		newVersionCmd(),
		newWebCmd(),
		newTUICmd(),
	)
	return cmd
}

// newTUICmd returns a non-nil TUI command.
func newTUICmd() *cobra.Command {
	opts := tuiOptions{
		cfgPath: "onr.yaml",
		stdin:   os.Stdin,
		stdout:  os.Stdout,
	}
	cmd := &cobra.Command{
		Use:   "tui",
		Short: "Open interactive TUI",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runTUIWithOptions(opts)
		},
	}
	fs := cmd.Flags()
	fs.StringVarP(&opts.cfgPath, "config", "c", "onr.yaml", "config yaml path")
	return cmd
}

// tuiOptions holds parsed flag values for the tui subcommand.
// cfgPath, stdin, and stdout must be set before calling runTUIWithOptions.
type tuiOptions struct {
	cfgPath string
	stdin   *os.File
	stdout  *os.File
}

// runTUIWithOptions starts the interactive TUI using the parsed options.
// opts.cfgPath, opts.stdin, and opts.stdout must all be non-nil.
func runTUIWithOptions(opts tuiOptions) error {
	return tui.Run(opts.cfgPath, opts.stdin, opts.stdout)
}
