package dslconfig

import (
	"testing"

	"github.com/r9s-ai/open-next-router/onr-core/pkg/dslmeta"
)

func TestLastScalarPathKey(t *testing.T) {
	for path, want := range map[string]string{
		"$.duration":                   "duration",
		"$.parameters.durationSeconds": "durationSeconds",
		"$.parameters.numberOfVideos":  "numberOfVideos",
		"$.parameters.resolution":      "resolution",
		"$.a.b.c":                      "c",
		"$.foo[0]":                     "foo", // bracket stripped, segment before it
		"$.foo[0].bar":                 "bar", // last dotted segment
		"$":                            "",    // root path has no key
		"duration":                     "",    // missing $. prefix
		"":                             "",    // empty
		"  $.padded.key  ":             "key", // trimmed
	} {
		if got := lastScalarPathKey(path); got != want {
			t.Errorf("lastScalarPathKey(%q) = %q, want %q", path, got, want)
		}
	}
}

// source=request reads from the request body, not the response, even when
// the same path exists in both.
func TestExtractUsageRoot_ScalarSourceRequest(t *testing.T) {
	roots := []usageRootConfig{
		{Path: "$.parameters.durationSeconds", Source: "request"},
	}
	reqRoot := map[string]any{
		"parameters": map[string]any{"durationSeconds": 5.0},
	}
	respRoot := map[string]any{
		"parameters": map[string]any{"durationSeconds": 99.0},
	}
	got := extractUsageRootWithEvent("", reqRoot, respRoot, roots)
	if got == nil {
		t.Fatal("expected non-nil merged root")
	}
	if v, _ := got["durationSeconds"].(float64); v != 5.0 {
		t.Errorf("durationSeconds = %v, want 5.0 from request", got["durationSeconds"])
	}
}

// Multiple scalar source=request rules each contribute their own key.
func TestExtractUsageRoot_MultipleScalarSourceRequest(t *testing.T) {
	roots := []usageRootConfig{
		{Path: "$.parameters.durationSeconds", Source: "request"},
		{Path: "$.parameters.resolution", Source: "request"},
		{Path: "$.parameters.numberOfVideos", Source: "request"},
	}
	reqRoot := map[string]any{
		"parameters": map[string]any{
			"durationSeconds": 5.0,
			"resolution":      "1080p",
			"numberOfVideos":  float64(2),
		},
	}
	got := extractUsageRootWithEvent("", reqRoot, nil, roots)
	if got == nil {
		t.Fatal("expected non-nil merged root")
	}
	if v, _ := got["durationSeconds"].(float64); v != 5.0 {
		t.Errorf("durationSeconds = %v, want 5.0", got["durationSeconds"])
	}
	if v, _ := got["resolution"].(string); v != "1080p" {
		t.Errorf("resolution = %v, want 1080p", got["resolution"])
	}
	if v, _ := got["numberOfVideos"].(float64); v != 2.0 {
		t.Errorf("numberOfVideos = %v, want 2", got["numberOfVideos"])
	}
}

// Without source=request the default source is the response body.
func TestExtractUsageRoot_DefaultSourceReadsResponse(t *testing.T) {
	roots := []usageRootConfig{
		{Path: "$.parameters.durationSeconds"},
	}
	reqRoot := map[string]any{
		"parameters": map[string]any{"durationSeconds": 5.0},
	}
	respRoot := map[string]any{
		"parameters": map[string]any{"durationSeconds": 8.0},
	}
	got := extractUsageRootWithEvent("", reqRoot, respRoot, roots)
	if got == nil {
		t.Fatal("expected non-nil merged root")
	}
	if v, _ := got["durationSeconds"].(float64); v != 8.0 {
		t.Errorf("durationSeconds = %v, want 8.0 from response", got["durationSeconds"])
	}
}

// When the request root is nil, source=request rules contribute nothing.
func TestExtractUsageRoot_MissingRequestRoot(t *testing.T) {
	roots := []usageRootConfig{
		{Path: "$.parameters.durationSeconds", Source: "request"},
	}
	got := extractUsageRootWithEvent("", nil, nil, roots)
	if len(got) != 0 {
		t.Errorf("expected empty root when reqRoot is nil, got %v", got)
	}
}

// Integration via ExtractUsage: usage.UsageRoot carries scalar source=request values
// extracted from meta.RequestBody, not from the response body.
func TestExtractUsage_UsageRootScalarSourceRequest(t *testing.T) {
	cfg := UsageExtractConfig{
		Mode: usageModeCustom,
		usageRoots: []usageRootConfig{
			{Path: "$.parameters.durationSeconds", Source: "request"},
			{Path: "$.parameters.numberOfVideos", Source: "request"},
		},
	}
	meta := &dslmeta.Meta{
		RequestBody:        []byte(`{"parameters":{"durationSeconds":7.0,"numberOfVideos":3}}`),
		RequestContentType: "application/json",
	}
	usage, _, err := ExtractUsage(meta, &cfg, []byte(`{}`))
	if err != nil {
		t.Fatalf("ExtractUsage: %v", err)
	}
	if usage == nil {
		t.Fatal("expected usage")
	}
	if v, _ := usage.UsageRoot["durationSeconds"].(float64); v != 7.0 {
		t.Errorf("UsageRoot.durationSeconds = %v, want 7.0", usage.UsageRoot["durationSeconds"])
	}
	if v, _ := usage.UsageRoot["numberOfVideos"].(float64); v != 3.0 {
		t.Errorf("UsageRoot.numberOfVideos = %v, want 3", usage.UsageRoot["numberOfVideos"])
	}
}

// Response body values must not bleed into source=request roots even when
// the response happens to contain fields at the same path.
func TestExtractUsage_UsageRootSourceRequestIgnoresResponse(t *testing.T) {
	cfg := UsageExtractConfig{
		Mode: usageModeCustom,
		usageRoots: []usageRootConfig{
			{Path: "$.parameters.durationSeconds", Source: "request"},
		},
	}
	meta := &dslmeta.Meta{
		RequestBody:        []byte(`{"parameters":{"durationSeconds":5.0}}`),
		RequestContentType: "application/json",
	}
	// Response also contains the same path with a different value.
	usage, _, err := ExtractUsage(meta, &cfg, []byte(`{"parameters":{"durationSeconds":99.0}}`))
	if err != nil {
		t.Fatalf("ExtractUsage: %v", err)
	}
	if usage == nil {
		t.Fatal("expected usage")
	}
	if v, _ := usage.UsageRoot["durationSeconds"].(float64); v != 5.0 {
		t.Errorf("UsageRoot.durationSeconds = %v, want 5.0 from request (not 99 from response)", usage.UsageRoot["durationSeconds"])
	}
}

// key= stores the sub-object under its own name rather than flattening its fields.
func TestExtractUsageRoot_KeyedMerge(t *testing.T) {
	roots := []usageRootConfig{
		{Path: "$.usage"},
		{Path: "$.tool_usage", Key: "tool_usage"},
	}
	respRoot := map[string]any{
		"usage": map[string]any{
			"input_tokens":  float64(100),
			"output_tokens": float64(50),
		},
		"tool_usage": map[string]any{
			"web_search": map[string]any{"num_requests": float64(3)},
		},
	}
	got := extractUsageRootWithEvent("", nil, respRoot, roots)
	if got == nil {
		t.Fatal("expected non-nil merged root")
	}
	// $.usage fields are flattened at the root level.
	if v, _ := got["input_tokens"].(float64); v != 100 {
		t.Errorf("input_tokens = %v, want 100", got["input_tokens"])
	}
	// $.tool_usage is preserved under its own key, not flattened.
	toolUsage, ok := got["tool_usage"].(map[string]any)
	if !ok {
		t.Fatalf("tool_usage = %T (%v), want map", got["tool_usage"], got["tool_usage"])
	}
	webSearch, ok := toolUsage["web_search"].(map[string]any)
	if !ok {
		t.Fatalf("tool_usage.web_search = %T, want map", toolUsage["web_search"])
	}
	if v, _ := webSearch["num_requests"].(float64); v != 3 {
		t.Errorf("tool_usage.web_search.num_requests = %v, want 3", webSearch["num_requests"])
	}
	// web_search must NOT have been flattened into the root.
	if _, present := got["web_search"]; present {
		t.Error("web_search must not appear at root level when key= is set")
	}
}

// key= with repeated extraction merges into the existing map rather than overwriting.
func TestExtractUsageRoot_KeyedMerge_ExistingEntryMerged(t *testing.T) {
	roots := []usageRootConfig{
		{Path: "$.first", Key: "tool_usage"},
		{Path: "$.second", Key: "tool_usage"},
	}
	respRoot := map[string]any{
		"first":  map[string]any{"a": float64(1)},
		"second": map[string]any{"b": float64(2)},
	}
	got := extractUsageRootWithEvent("", nil, respRoot, roots)
	if got == nil {
		t.Fatal("expected non-nil merged root")
	}
	tu, ok := got["tool_usage"].(map[string]any)
	if !ok {
		t.Fatalf("tool_usage = %T, want map", got["tool_usage"])
	}
	if v, _ := tu["a"].(float64); v != 1 {
		t.Errorf("tool_usage.a = %v, want 1", tu["a"])
	}
	if v, _ := tu["b"].(float64); v != 2 {
		t.Errorf("tool_usage.b = %v, want 2", tu["b"])
	}
}

// DSL round-trip: ParseUsageMode correctly parses usage_root key=.
func TestParseUsageMode_UsageRootKey(t *testing.T) {
	cfg, err := ParseUsageMode("usage_modes.conf", `
usage_mode "qwen_resp" {
  usage_root path="$.usage";
  usage_root path="$.tool_usage" key="tool_usage";
  usage_root path="$.prompt_cache_options" key="prompt_cache_options";
}
`, "qwen_resp")
	if err != nil {
		t.Fatalf("ParseUsageMode: %v", err)
	}
	plan := cfg.CompiledPlan(nil)
	if len(plan.UsageRoots) != 3 {
		t.Fatalf("UsageRoots count = %d, want 3", len(plan.UsageRoots))
	}
	byPath := make(map[string]UsageRoot, len(plan.UsageRoots))
	for _, r := range plan.UsageRoots {
		byPath[r.Path] = r
	}
	if byPath["$.usage"].Key != "" {
		t.Errorf("$.usage key = %q, want empty", byPath["$.usage"].Key)
	}
	if byPath["$.tool_usage"].Key != "tool_usage" {
		t.Errorf("$.tool_usage key = %q, want \"tool_usage\"", byPath["$.tool_usage"].Key)
	}
	if byPath["$.prompt_cache_options"].Key != "prompt_cache_options" {
		t.Errorf("$.prompt_cache_options key = %q, want \"prompt_cache_options\"", byPath["$.prompt_cache_options"].Key)
	}
}

// Integration: keyed sub-objects appear in UsageRoot and usage_fact can read
// nested paths within them (e.g. $.tool_usage.web_search.num_requests).
func TestExtractUsage_UsageRootKeyedMerge(t *testing.T) {
	cfg, err := ParseUsageMode("usage_modes.conf", `
usage_mode "qwen_resp" {
  usage_root path="$.usage";
  usage_root path="$.tool_usage" key="tool_usage";
  usage_fact input token path="$.input_tokens";
  usage_fact output token path="$.output_tokens";
  usage_fact server_tool.web_search call path="$.tool_usage.web_search.num_requests";
}
`, "qwen_resp")
	if err != nil {
		t.Fatalf("ParseUsageMode: %v", err)
	}
	body := []byte(`{
	  "usage": {"input_tokens": 200, "output_tokens": 80},
	  "tool_usage": {"web_search": {"num_requests": 5}}
	}`)
	usage, _, err := ExtractUsage(&dslmeta.Meta{}, &cfg, body)
	if err != nil {
		t.Fatalf("ExtractUsage: %v", err)
	}
	if usage == nil {
		t.Fatal("expected usage")
	}
	if usage.InputTokens != 200 {
		t.Errorf("InputTokens = %d, want 200", usage.InputTokens)
	}
	// tool_usage preserved as keyed sub-object in UsageRoot.
	tu, ok := usage.UsageRoot["tool_usage"].(map[string]any)
	if !ok {
		t.Fatalf("UsageRoot[\"tool_usage\"] = %T, want map", usage.UsageRoot["tool_usage"])
	}
	ws, ok := tu["web_search"].(map[string]any)
	if !ok {
		t.Fatalf("tool_usage[\"web_search\"] = %T, want map", tu["web_search"])
	}
	if v, _ := ws["num_requests"].(float64); v != 5 {
		t.Errorf("tool_usage.web_search.num_requests = %v, want 5", ws["num_requests"])
	}
	// num_requests must not be flattened into root.
	if _, present := usage.UsageRoot["num_requests"]; present {
		t.Error("num_requests must not appear at UsageRoot top level when key= is set")
	}
}

// key= combined with exclude= must strip excluded fields from the stored sub-object.
func TestExtractUsageRoot_KeyedMerge_ExcludeApplied(t *testing.T) {
	roots := []usageRootConfig{
		{Path: "$.tool_usage", Key: "tool_usage", ExcludeFields: []string{"secret"}},
	}
	respRoot := map[string]any{
		"tool_usage": map[string]any{
			"web_search": map[string]any{"num_requests": float64(3)},
			"secret":     "should-be-removed",
		},
	}
	got := extractUsageRootWithEvent("", nil, respRoot, roots)
	if got == nil {
		t.Fatal("expected non-nil merged root")
	}
	tu, ok := got["tool_usage"].(map[string]any)
	if !ok {
		t.Fatalf("tool_usage = %T, want map", got["tool_usage"])
	}
	if _, present := tu["secret"]; present {
		t.Error("excluded field \"secret\" must not appear inside keyed sub-object")
	}
	ws, ok := tu["web_search"].(map[string]any)
	if !ok {
		t.Fatalf("tool_usage.web_search = %T, want map", tu["web_search"])
	}
	if v, _ := ws["num_requests"].(float64); v != 3 {
		t.Errorf("tool_usage.web_search.num_requests = %v, want 3", v)
	}
}

// key= + exclude= must also strip excluded fields when merging into an existing keyed entry.
func TestExtractUsageRoot_KeyedMerge_ExcludeApplied_ExistingEntry(t *testing.T) {
	roots := []usageRootConfig{
		{Path: "$.first", Key: "tool_usage", ExcludeFields: []string{"secret"}},
		{Path: "$.second", Key: "tool_usage", ExcludeFields: []string{"secret"}},
	}
	respRoot := map[string]any{
		"first":  map[string]any{"a": float64(1), "secret": "bad"},
		"second": map[string]any{"b": float64(2), "secret": "also-bad"},
	}
	got := extractUsageRootWithEvent("", nil, respRoot, roots)
	if got == nil {
		t.Fatal("expected non-nil merged root")
	}
	tu, ok := got["tool_usage"].(map[string]any)
	if !ok {
		t.Fatalf("tool_usage = %T, want map", got["tool_usage"])
	}
	if _, present := tu["secret"]; present {
		t.Error("excluded field \"secret\" must not appear inside keyed sub-object after merge")
	}
	if v, _ := tu["a"].(float64); v != 1 {
		t.Errorf("tool_usage.a = %v, want 1", v)
	}
	if v, _ := tu["b"].(float64); v != 2 {
		t.Errorf("tool_usage.b = %v, want 2", v)
	}
}

// exclude= on one rule does not prevent another rule (without exclude=) from
// introducing the same key into the merged result. ExcludeFields is per-rule,
// not a global filter over the final merged dict.
func TestExtractUsageRoot_FlatMerge_ExcludeDoesNotAffectOtherRules(t *testing.T) {
	roots := []usageRootConfig{
		{Path: "$.usage_a", ExcludeFields: []string{"secret"}},
		{Path: "$.usage_b"}, // no ExcludeFields — will re-introduce "secret"
	}
	respRoot := map[string]any{
		"usage_a": map[string]any{"tokens": float64(10), "secret": "from_a"},
		"usage_b": map[string]any{"secret": "from_b"},
	}
	got := extractUsageRootWithEvent("", nil, respRoot, roots)
	if got == nil {
		t.Fatal("expected non-nil merged root")
	}
	// rule A's exclude removed "secret" from usage_a, but rule B re-introduced it.
	if _, present := got["secret"]; !present {
		t.Error("expected \"secret\" to appear from rule B (no exclude= set on that rule)")
	}
	if v, _ := got["tokens"].(float64); v != 10 {
		t.Errorf("tokens = %v, want 10", v)
	}
}

// ExcludeFields is silently ignored when the path resolves to a scalar (non-map)
// value: there are no top-level fields to drop from a string or number.
func TestExtractUsageRoot_ScalarPath_ExcludeFieldsIgnored(t *testing.T) {
	roots := []usageRootConfig{
		// "output_tokens" is in ExcludeFields but the path resolves to a scalar —
		// the list has no effect and the value is stored under the derived key.
		{Path: "$.input_tokens", ExcludeFields: []string{"output_tokens"}},
	}
	respRoot := map[string]any{
		"input_tokens": float64(42),
	}
	got := extractUsageRootWithEvent("", nil, respRoot, roots)
	if got == nil {
		t.Fatal("expected non-nil merged root")
	}
	// Scalar value is stored under the derived key "input_tokens".
	if v, _ := got["input_tokens"].(float64); v != 42 {
		t.Errorf("input_tokens = %v, want 42", v)
	}
}

// DSL round-trip: ParseUsageMode correctly parses usage_root with source=request.
func TestParseUsageMode_UsageRootSourceRequest(t *testing.T) {
	cfg, err := ParseUsageMode("usage_modes.conf", `
usage_mode "veo_params" {
  usage_root path="$.parameters.durationSeconds" source=request;
  usage_root path="$.parameters.resolution" source=request;
  usage_root path="$.parameters.numberOfVideos" source=request;
}
`, "veo_params")
	if err != nil {
		t.Fatalf("ParseUsageMode: %v", err)
	}
	plan := cfg.CompiledPlan(nil)
	if len(plan.UsageRoots) != 3 {
		t.Fatalf("UsageRoots count = %d, want 3", len(plan.UsageRoots))
	}
	wantPaths := map[string]bool{
		"$.parameters.durationSeconds": true,
		"$.parameters.resolution":      true,
		"$.parameters.numberOfVideos":  true,
	}
	for _, root := range plan.UsageRoots {
		if root.Source != "request" {
			t.Errorf("UsageRoot %q: Source = %q, want %q", root.Path, root.Source, "request")
		}
		if !wantPaths[root.Path] {
			t.Errorf("unexpected path %q in UsageRoots", root.Path)
		}
	}
}
