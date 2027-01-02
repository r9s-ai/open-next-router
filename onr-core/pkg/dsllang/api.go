package dsllang

// CollectDiagnostics returns DSL syntax and semantic diagnostics for text.
// uri is the file URI or absolute path; it may be empty (some semantic checks are skipped).
// text is the raw DSL source; it may be empty (returns nil).
func CollectDiagnostics(uri, text string) []Diagnostic {
	return collectDiagnostics(uri, text)
}

// AnalyzeSyntax returns syntax-only diagnostics for DSL text.
// text may be empty (returns nil).
func AnalyzeSyntax(text string) []Diagnostic {
	return analyze(text)
}

// AnalyzeSemanticModes returns diagnostics for static directive mode values.
// text may be empty (returns nil).
func AnalyzeSemanticModes(text string) []Diagnostic {
	return analyzeSemanticModes(text)
}

// AnalyzeSemantic returns diagnostics from full DSL semantic validation.
// uri is the file URI or absolute path used to locate peer config files; may be empty.
// text may be empty (returns nil).
func AnalyzeSemantic(uri, text string) []Diagnostic {
	return analyzeSemantic(uri, text)
}

// SemanticDirectivePosition returns the best directive position for a semantic
// validation message.
// text is the full DSL source; msg is the validation error message used to
// extract the directive name via regex.
// Returns line, character (zero-based), and whether a position was found.
func SemanticDirectivePosition(text, msg string) (int, int, bool) {
	return semanticDirectivePosition(text, msg)
}

// SemanticDirectivePositionWithScope returns the best directive position for a
// structured semantic validation issue.
// text is the full DSL source.
// directive is the directive keyword to locate (not pre-trimmed).
// scope is a dotted scope path used to infer the containing block; may be empty.
// Returns line, character (zero-based), and whether a position was found.
func SemanticDirectivePositionWithScope(text, directive, scope string) (int, int, bool) {
	return semanticDirectivePositionWithScope(text, directive, scope)
}

// DiagnosticFromSemanticMessage returns a diagnostic derived from a semantic
// validation message.
// text is the full DSL source used for position lookup.
// msg is the validation error message; falls back to position (0,0) when no
// directive can be inferred.
func DiagnosticFromSemanticMessage(text, msg string) Diagnostic {
	return diagnosticFromSemanticMessage(text, msg)
}

// ProviderNameFromURI infers a provider name from a file URI or absolute path.
// uri may be a file:// URI or a bare absolute path; returns "" when uri is empty.
func ProviderNameFromURI(uri string) string {
	return providerNameFromURI(uri)
}

// SemanticTokenLegend describes token type indexes used by CollectSemanticTokens.
type SemanticTokenLegend struct {
	TokenTypes     []string `json:"tokenTypes"`
	TokenModifiers []string `json:"tokenModifiers"`
}

// SemanticTokens is encoded using the LSP semanticTokens/full integer format.
type SemanticTokens struct {
	Data []uint32 `json:"data"`
}

// CollectSemanticTokens returns semantic token data for DSL text.
func CollectSemanticTokens(text string) SemanticTokens {
	tokens := semanticTokensFull(text)
	return SemanticTokens(tokens)
}

// CollectHover returns directive hover documentation for a text position.
// text is the full DSL source; it may be empty (returns nil, false).
// pos must use zero-based line and character offsets.
func CollectHover(text string, pos Position) (*Hover, bool) {
	return collectHover(text, pos)
}

// CollectSemanticTokenLegend returns the token legend for CollectSemanticTokens.
func CollectSemanticTokenLegend() SemanticTokenLegend {
	return SemanticTokenLegend{
		TokenTypes:     append([]string(nil), semanticTokenLegendTypes...),
		TokenModifiers: []string{},
	}
}

// EndPosition returns the zero-based document end position.
// text may be empty (returns Position{0,0}).
func EndPosition(text string) Position {
	return endPosition(text)
}

// Max returns the larger of a and b.
func Max(a, b int) int {
	return max(a, b)
}
