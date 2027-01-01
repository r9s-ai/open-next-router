package apitransform

import (
	"fmt"
	"strings"
)

// unsupportedModeError returns a formatted error for an unrecognized op/mode
// combination. op and mode are not pre-trimmed; they are used verbatim in the
// message.
func unsupportedModeError(op, mode string) error {
	return fmt.Errorf("unsupported %s mode %q", strings.TrimSpace(op), strings.TrimSpace(mode))
}
