package dsllang

// FormatOptions controls indentation behavior for ONR DSL formatting.
type FormatOptions struct {
	TabSize      int  `json:"tabSize"`
	InsertSpaces bool `json:"insertSpaces"`
}

// FormatText formats ONR DSL text using stable indentation rules.
// text may be empty (returns "").
// opts.TabSize must be > 0 and <= 16; values outside that range default to 2.
// opts.InsertSpaces selects spaces (true) or tabs (false).
func FormatText(text string, opts FormatOptions) string {
	return formatDocument(text, formattingOptions(opts))
}
