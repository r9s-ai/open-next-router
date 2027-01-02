package dslmetadata

import "strings"

// NormalizeProviderConfig returns a cleaned copy of cfg.
// All string fields are TrimSpace'd and lowercased where appropriate;
// pointer fields (Metadata, Auth, Upstream, Request, Models, Balance, UsageFacts)
// are set to nil when they carry no meaningful data after normalization.
// cfg is passed by value; the original is not modified.
func NormalizeProviderConfig(cfg ProviderConfig) ProviderConfig {
	out := ProviderConfig{
		Routes: normalizeRoutes(cfg.Routes),
	}
	if cfg.Metadata != nil {
		metadata := ProviderMetadata{
			ProviderFamily: strings.ToLower(strings.TrimSpace(cfg.Metadata.ProviderFamily)),
			SignalProfile:  strings.ToLower(strings.TrimSpace(cfg.Metadata.SignalProfile)),
		}
		if metadata.ProviderFamily != "" || metadata.SignalProfile != "" {
			out.Metadata = &metadata
		}
	}
	if cfg.Auth != nil {
		auth := ProviderAuth{
			Type:           strings.ToLower(strings.TrimSpace(cfg.Auth.Type)),
			Header:         strings.TrimSpace(cfg.Auth.Header),
			Mode:           strings.ToLower(strings.TrimSpace(cfg.Auth.Mode)),
			Scope:          strings.TrimSpace(cfg.Auth.Scope),
			TokenURL:       strings.TrimSpace(cfg.Auth.TokenURL),
			Service:        strings.ToLower(strings.TrimSpace(cfg.Auth.Service)),
			Credentials:    strings.ToLower(strings.TrimSpace(cfg.Auth.Credentials)),
			RequiresRegion: cfg.Auth.RequiresRegion,
		}
		if auth.Type != "" || auth.Header != "" || auth.Mode != "" || auth.Scope != "" || auth.TokenURL != "" || auth.Service != "" || auth.Credentials != "" || auth.RequiresRegion {
			out.Auth = &auth
		}
	}
	if cfg.Upstream != nil {
		upstream := ProviderUpstream{
			Transport: strings.ToLower(strings.TrimSpace(cfg.Upstream.Transport)),
		}
		if upstream.Transport != "" {
			out.Upstream = &upstream
		}
	}
	if cfg.Request != nil {
		req := normalizeProviderRequest(*cfg.Request)
		if providerRequestHasRules(req) {
			out.Request = &req
		}
	}
	if cfg.Models != nil {
		models := normalizeModels(*cfg.Models)
		if models.Mode != "" {
			out.Models = &models
		}
	}
	if cfg.Balance != nil {
		balance := normalizeBalance(*cfg.Balance)
		if balance.Mode != "" {
			out.Balance = &balance
		}
	}
	if cfg.UsageFacts != nil {
		usageFacts := normalizeUsageFacts(*cfg.UsageFacts)
		out.UsageFacts = &usageFacts
	}
	return out
}

// normalizeRoutes returns a cleaned copy of in, dropping entries where API or
// Path is empty after TrimSpace.
func normalizeRoutes(in []ProviderRoute) []ProviderRoute {
	if len(in) == 0 {
		return nil
	}
	out := make([]ProviderRoute, 0, len(in))
	for _, route := range in {
		api := strings.ToLower(strings.TrimSpace(route.API))
		path := strings.TrimSpace(route.Path)
		if api == "" || path == "" {
			continue
		}
		var streamPtr *bool
		if route.Stream != nil {
			v := *route.Stream
			streamPtr = &v
		}
		out = append(out, ProviderRoute{
			API:    api,
			Stream: streamPtr,
			Path:   path,
		})
	}
	return out
}

// normalizeProviderRequest returns a cleaned copy of in.
// Match entries with no meaningful transform rules are dropped.
func normalizeProviderRequest(in ProviderRequest) ProviderRequest {
	out := ProviderRequest{
		Defaults: normalizeRequestTransform(in.Defaults),
	}
	for _, match := range in.Matches {
		api := strings.ToLower(strings.TrimSpace(match.API))
		transform := normalizeRequestTransform(match.Transform)
		if !requestTransformHasRules(transform) {
			continue
		}
		var streamPtr *bool
		if match.Stream != nil {
			v := *match.Stream
			streamPtr = &v
		}
		out.Matches = append(out.Matches, RequestTransformMatch{
			API:       api,
			Stream:    streamPtr,
			Transform: transform,
		})
	}
	return out
}

// normalizeRequestTransform returns a cleaned copy of in with all string fields
// TrimSpace'd and empty-after-trim slices/maps replaced with nil.
func normalizeRequestTransform(in RequestTransform) RequestTransform {
	return RequestTransform{
		ModelMap: ModelMap{
			Map:         normalizeStringMap(in.ModelMap.Map),
			DefaultExpr: strings.TrimSpace(in.ModelMap.DefaultExpr),
		},
		ValidationRules:    normalizeValidationRules(in.ValidationRules),
		InlineFiles:        normalizeInlineFiles(in.InlineFiles),
		JSONOps:            normalizeJSONOps(in.JSONOps),
		AfterReqMapJSONOps: normalizeJSONOps(in.AfterReqMapJSONOps),
		ReqMapMode:         strings.TrimSpace(in.ReqMapMode),
	}
}

// normalizeInlineFiles returns a copy of in with Field TrimSpace'd per entry.
// Returns nil when in is empty.
func normalizeInlineFiles(in []ReqInlineFileRule) []ReqInlineFileRule {
	if len(in) == 0 {
		return nil
	}
	out := make([]ReqInlineFileRule, 0, len(in))
	for _, rule := range in {
		item := rule
		item.Field = strings.TrimSpace(rule.Field)
		out = append(out, item)
	}
	return out
}

// normalizeValidationRules returns a cleaned copy of in, dropping entries where
// Op or Source is empty after TrimSpace.
func normalizeValidationRules(in []RequestValidationRule) []RequestValidationRule {
	if len(in) == 0 {
		return nil
	}
	out := make([]RequestValidationRule, 0, len(in))
	for _, rule := range in {
		item := rule
		item.Op = strings.TrimSpace(rule.Op)
		item.Source = strings.TrimSpace(rule.Source)
		item.Path = strings.TrimSpace(rule.Path)
		item.Name = strings.TrimSpace(rule.Name)
		item.Type = strings.TrimSpace(rule.Type)
		item.Values = trimStringSlice(rule.Values)
		if item.Op == "" || item.Source == "" {
			continue
		}
		out = append(out, item)
	}
	return out
}

// normalizeJSONOps returns a cleaned copy of in, dropping entries where Op is
// empty after TrimSpace.  All string fields are TrimSpace'd.
func normalizeJSONOps(in []JSONOp) []JSONOp {
	if len(in) == 0 {
		return nil
	}
	out := make([]JSONOp, 0, len(in))
	for _, op := range in {
		item := JSONOp{
			Op:         strings.TrimSpace(op.Op),
			Path:       strings.TrimSpace(op.Path),
			FromPath:   strings.TrimSpace(op.FromPath),
			ToPath:     strings.TrimSpace(op.ToPath),
			ValueExpr:  strings.TrimSpace(op.ValueExpr),
			HeaderName: strings.TrimSpace(op.HeaderName),
			FieldName:  strings.TrimSpace(op.FieldName),
			Patterns:   trimStringSlice(op.Patterns),
			Separator:  strings.TrimSpace(op.Separator),
			Event:      strings.TrimSpace(op.Event),
			MaxCount:   op.MaxCount,
		}
		if item.Op == "" {
			continue
		}
		out = append(out, item)
	}
	return out
}

// normalizeModels returns a cleaned copy of in with string fields TrimSpace'd
// and lowercase-normalized.  Mode defaults to "openai"/"gemini"-specific defaults
// or "custom" when any rule is present but Mode is empty.
// Method defaults to "GET" when empty after trimming.
func normalizeModels(in ProviderModels) ProviderModels {
	out := in
	out.Mode = strings.ToLower(strings.TrimSpace(out.Mode))
	out.Method = strings.TrimSpace(out.Method)
	out.Path = strings.TrimSpace(out.Path)
	out.IDPaths = trimStringSlice(out.IDPaths)
	out.IDRegex = strings.TrimSpace(out.IDRegex)
	out.IDAllowRegex = strings.TrimSpace(out.IDAllowRegex)
	out.Headers = normalizeHeaderOps(out.Headers)
	if out.Method == "" {
		out.Method = "GET"
	}
	switch out.Mode {
	case "openai":
		if out.Path == "" {
			out.Path = "/v1/models"
		}
		if len(out.IDPaths) == 0 {
			out.IDPaths = []string{"$.data[*].id"}
		}
	case "gemini":
		if out.Path == "" {
			out.Path = "/v1beta/models"
		}
		if len(out.IDPaths) == 0 {
			out.IDPaths = []string{"$.models[*].name"}
		}
		if out.IDRegex == "" {
			out.IDRegex = "^models/(.+)$"
		}
	}
	if out.Mode == "" && hasAnyModelsRule(out) {
		out.Mode = "custom"
	}
	return out
}

// normalizeBalance returns a cleaned copy of in with string fields TrimSpace'd.
// Mode defaults to "custom" when any rule is present but Mode is empty.
// Method defaults to "GET" when empty after trimming.
func normalizeBalance(in ProviderBalance) ProviderBalance {
	out := in
	out.Mode = strings.ToLower(strings.TrimSpace(out.Mode))
	out.Method = strings.TrimSpace(out.Method)
	out.Path = strings.TrimSpace(out.Path)
	out.BalancePath = strings.TrimSpace(out.BalancePath)
	out.BalanceExpr = strings.TrimSpace(out.BalanceExpr)
	out.UsedPath = strings.TrimSpace(out.UsedPath)
	out.UsedExpr = strings.TrimSpace(out.UsedExpr)
	out.Unit = strings.TrimSpace(out.Unit)
	out.SubscriptionPath = strings.TrimSpace(out.SubscriptionPath)
	out.UsagePath = strings.TrimSpace(out.UsagePath)
	out.Headers = normalizeHeaderOps(out.Headers)
	if out.Method == "" {
		out.Method = "GET"
	}
	if out.Mode == "" && hasAnyBalanceRule(out) {
		out.Mode = "custom"
	}
	return out
}

// normalizeHeaderOps returns a cleaned copy of in, dropping entries where Op is
// empty after TrimSpace.  All string fields are TrimSpace'd.
func normalizeHeaderOps(in []HeaderOp) []HeaderOp {
	if len(in) == 0 {
		return nil
	}
	out := make([]HeaderOp, 0, len(in))
	for _, op := range in {
		item := HeaderOp{
			Op:        strings.TrimSpace(op.Op),
			NameExpr:  strings.TrimSpace(op.NameExpr),
			ValueExpr: strings.TrimSpace(op.ValueExpr),
			Patterns:  trimStringSlice(op.Patterns),
			Separator: strings.TrimSpace(op.Separator),
		}
		if item.Op == "" {
			continue
		}
		out = append(out, item)
	}
	return out
}

// normalizeUsageFacts returns a cleaned copy of in.
func normalizeUsageFacts(in ProviderUsageFacts) ProviderUsageFacts {
	return ProviderUsageFacts{
		Defaults: normalizeUsageFactList(in.Defaults),
		Matches:  normalizeUsageFactMatches(in.Matches),
	}
}

// normalizeUsageFactMatches returns a cleaned copy of in, dropping entries with
// no facts after normalization.
func normalizeUsageFactMatches(in []UsageFactMatch) []UsageFactMatch {
	if len(in) == 0 {
		return nil
	}
	out := make([]UsageFactMatch, 0, len(in))
	for _, match := range in {
		api := strings.ToLower(strings.TrimSpace(match.API))
		facts := normalizeUsageFactList(match.Facts)
		if len(facts) == 0 {
			continue
		}
		var streamPtr *bool
		if match.Stream != nil {
			v := *match.Stream
			streamPtr = &v
		}
		out = append(out, UsageFactMatch{
			API:    api,
			Stream: streamPtr,
			Facts:  facts,
		})
	}
	return out
}

// normalizeUsageFactList returns a cleaned copy of in, dropping entries where
// Dimension or Unit is empty after TrimSpace+lowercase.
func normalizeUsageFactList(in []UsageFact) []UsageFact {
	if len(in) == 0 {
		return nil
	}
	out := make([]UsageFact, 0, len(in))
	for _, fact := range in {
		dimension := strings.ToLower(strings.TrimSpace(fact.Dimension))
		unit := strings.ToLower(strings.TrimSpace(fact.Unit))
		if dimension == "" || unit == "" {
			continue
		}
		out = append(out, UsageFact{
			Dimension:  dimension,
			Unit:       unit,
			Source:     strings.ToLower(strings.TrimSpace(fact.Source)),
			Path:       strings.TrimSpace(fact.Path),
			CountPath:  strings.TrimSpace(fact.CountPath),
			SumPath:    strings.TrimSpace(fact.SumPath),
			Expr:       strings.TrimSpace(fact.Expr),
			Type:       strings.TrimSpace(fact.Type),
			Status:     strings.TrimSpace(fact.Status),
			Event:      strings.TrimSpace(fact.Event),
			Fallback:   fact.Fallback,
			Attributes: normalizeAttributes(fact.Attributes),
		})
	}
	return out
}

// normalizeStringMap returns a copy of in with keys and values TrimSpace'd,
// dropping entries where either key or value is empty after trimming.
// Returns nil when in is empty or all entries are dropped.
func normalizeStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for rawKey, rawValue := range in {
		key := strings.TrimSpace(rawKey)
		value := strings.TrimSpace(rawValue)
		if key == "" || value == "" {
			continue
		}
		out[key] = value
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// normalizeAttributes returns a copy of in with keys and values TrimSpace'd and
// lowercased, dropping entries where either is empty.
// Returns nil when in is empty or all entries are dropped.
func normalizeAttributes(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for rawKey, rawValue := range in {
		key := strings.ToLower(strings.TrimSpace(rawKey))
		value := strings.ToLower(strings.TrimSpace(rawValue))
		if key == "" || value == "" {
			continue
		}
		out[key] = value
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// trimStringSlice returns a copy of in with each element TrimSpace'd,
// dropping empty-after-trim values.  Returns nil when in is empty.
func trimStringSlice(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, value := range in {
		if v := strings.TrimSpace(value); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// providerRequestHasRules reports whether cfg contains any non-trivial transform
// rules in defaults or any match entry.
func providerRequestHasRules(cfg ProviderRequest) bool {
	if requestTransformHasRules(cfg.Defaults) {
		return true
	}
	for _, match := range cfg.Matches {
		if requestTransformHasRules(match.Transform) {
			return true
		}
	}
	return false
}

// requestTransformHasRules reports whether t has any configured transform entries.
func requestTransformHasRules(t RequestTransform) bool {
	return len(t.ModelMap.Map) > 0 ||
		strings.TrimSpace(t.ModelMap.DefaultExpr) != "" ||
		len(t.ValidationRules) > 0 ||
		len(t.InlineFiles) > 0 ||
		len(t.JSONOps) > 0 ||
		len(t.AfterReqMapJSONOps) > 0 ||
		strings.TrimSpace(t.ReqMapMode) != ""
}

// hasAnyModelsRule reports whether cfg has any models-query rules set.
func hasAnyModelsRule(cfg ProviderModels) bool {
	return strings.TrimSpace(cfg.Path) != "" ||
		len(cfg.IDPaths) > 0 ||
		strings.TrimSpace(cfg.IDRegex) != "" ||
		strings.TrimSpace(cfg.IDAllowRegex) != "" ||
		len(cfg.Headers) > 0
}

// hasAnyBalanceRule reports whether cfg has any balance-query rules set.
func hasAnyBalanceRule(cfg ProviderBalance) bool {
	return strings.TrimSpace(cfg.Path) != "" ||
		strings.TrimSpace(cfg.BalancePath) != "" ||
		strings.TrimSpace(cfg.BalanceExpr) != "" ||
		strings.TrimSpace(cfg.UsedPath) != "" ||
		strings.TrimSpace(cfg.UsedExpr) != "" ||
		strings.TrimSpace(cfg.Unit) != "" ||
		strings.TrimSpace(cfg.SubscriptionPath) != "" ||
		strings.TrimSpace(cfg.UsagePath) != "" ||
		len(cfg.Headers) > 0
}
