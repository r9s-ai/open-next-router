package cli

import internalcli "github.com/r9s-ai/open-next-router/onr-admin/internal/cli"

// Run is the entry point for the onr-admin CLI. args is the command-line argument
// slice (os.Args[1:]). Returns an error if the command fails.
func Run(args []string) error {
	return internalcli.Run(args)
}
