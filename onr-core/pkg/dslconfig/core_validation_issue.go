package dslconfig

// ValidationIssue carries structured semantic validation context.
// It wraps the original validation error message and adds directive/scope hints
// for tooling (for example, LSP diagnostics positioning).
type ValidationIssue struct {
	Directive string
	Scope     string
	Err       error
}

// Error returns the underlying error message.
// Safe to call on a nil *ValidationIssue; returns "" in that case.
// e must not be nil.
func (e *ValidationIssue) Error() string {
	if e == nil || e.Err == nil {
		return ""
	}
	return e.Err.Error()
}

// Unwrap returns the wrapped error for errors.As/errors.Is unwrapping.
// Safe to call on a nil *ValidationIssue; returns nil in that case.
// e must not be nil.
func (e *ValidationIssue) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// validationIssue wraps err in a *ValidationIssue with the given scope and directive hints.
// Returns nil when err is nil.
// scope and directive are used by LSP tooling to position the diagnostic; they may be empty.
func validationIssue(err error, scope, directive string) error {
	if err == nil {
		return nil
	}
	return &ValidationIssue{
		Directive: directive,
		Scope:     scope,
		Err:       err,
	}
}
