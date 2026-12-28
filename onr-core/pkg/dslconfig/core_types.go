package dslconfig

// Usage is a minimal token usage structure extracted from upstream responses.
// It mirrors the fields used by next-router and common OpenAI-style responses.
type Usage struct {
	InputTokens      int `json:"input_tokens,omitempty"`
	OutputTokens     int `json:"output_tokens,omitempty"`
	PromptTokens     int `json:"prompt_tokens,omitempty"`
	CompletionTokens int `json:"completion_tokens,omitempty"`
	TotalTokens      int `json:"total_tokens,omitempty"`

	InputTokenDetails *ResponseTokenDetails `json:"input_tokens_details,omitempty"`

	FlatFields map[string]any `json:"-"`
	DebugFacts []UsageFact    `json:"-"`
	UsageRoot  map[string]any `json:"-"`
}

type ResponseTokenDetails struct {
	CachedTokens     int `json:"cached_tokens,omitempty"`
	CacheWriteTokens int `json:"cache_write_tokens,omitempty"`
}

// UsageFact is the canonical usage item produced after extraction.
// It can also carry rule metadata for debug output.
// UsageFact is the introspection / debug representation of one matched usage_fact
// rule after extraction. It mirrors usageFactConfig and is emitted in DebugFacts
// for every rule that fired during a billing extraction.
//
// CopyToRoot controls an optional observability shortcut: when true on any rule
// for a given dimension+unit, this fact's value is written into UpstreamUsageRoot
// (access_log) under the dimension name via last-write-wins semantics. This is
// useful for computed boolean flags (e.g. cache_explicit) that are derived from
// request-body scanning and would otherwise only appear in DebugFacts. The flag
// is OR-ed across all rules of the same dimension+unit, so it only needs to be
// set on one rule per dimension+unit.
type UsageFact struct {
	Dimension  string            `json:"dimension,omitempty"`
	Unit       string            `json:"unit,omitempty"`
	Quantity   float64           `json:"quantity,omitempty"`
	Attributes map[string]string `json:"attributes,omitempty"`
	Source     string            `json:"source,omitempty"`

	// Fallback marks this rule as a "best-effort aggregate" that fires when the upstream
	// does not report fine-grained breakdowns. Consumers that read individual TTL buckets
	// (e.g. openAICacheWriteTTLSplit, qwenOpenAICacheWriteTTLSplit) treat primary (non-fallback)
	// facts with known TTL attributes as authoritative and discard the fallback total when any
	// such primary fact is present. This prevents double-counting: the same usage is reported
	// once by the primary TTL facts and once by the aggregate fallback, and only the primary
	// set is used. DSL convention: an aggregate cache_write rule without TTL attrs must be
	// marked fallback=true; a rule that sets attr.ttl must NOT be marked fallback=true.
	Fallback      bool    `json:"fallback,omitempty"`
	Event         string  `json:"event,omitempty"`
	EventOptional bool    `json:"event_optional,omitempty"`
	Path          string  `json:"path,omitempty"`
	CountPath     string  `json:"count_path,omitempty"`
	SumPath       string  `json:"sum_path,omitempty"`
	LenPath       string  `json:"len_path,omitempty"`
	Expr          string  `json:"expr,omitempty"`
	Type          string  `json:"type,omitempty"`
	Status        string  `json:"status,omitempty"`
	WhenPath      string  `json:"when_path,omitempty"`
	WhenEq        string  `json:"when_eq,omitempty"`
	Scale         float64 `json:"scale,omitempty"`
	CopyToRoot    bool    `json:"copy_to_root,omitempty"`
}

// UsageRoot describes one usage_root extraction rule in DSL/runtime.
type UsageRoot struct {
	Path          string   `json:"path,omitempty"`
	Key           string   `json:"key,omitempty"`
	Event         string   `json:"event,omitempty"`
	EventOptional bool     `json:"event_optional,omitempty"`
	ExcludeFields []string `json:"exclude_fields,omitempty"`
	Source        string   `json:"source,omitempty"`
}

// UsageExecutionPlan is the normalized internal plan used after usage_extract
// syntax sugar and compatibility-layer fields are compiled into explicit rules.
type UsageExecutionPlan struct {
	Mode            string      `json:"mode,omitempty"`
	UsageRoots      []UsageRoot `json:"usage_roots,omitempty"`
	Facts           []UsageFact `json:"facts,omitempty"`
	TotalTokensExpr string      `json:"total_tokens_expr,omitempty"`
}

type MatchUsageExecutionPlan struct {
	API    string             `json:"api,omitempty"`
	Stream *bool              `json:"stream,omitempty"`
	Plan   UsageExecutionPlan `json:"plan,omitempty"`
}

type ProviderUsageExecutionPlan struct {
	Defaults UsageExecutionPlan        `json:"defaults,omitempty"`
	Matches  []MatchUsageExecutionPlan `json:"matches,omitempty"`
}
