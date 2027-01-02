package dslmetadata

import "strings"

// SelectRoute finds the first route in routes that matches api and stream.
// routes may be nil (returns false).
// api is TrimSpace'd and lowercased internally; it must be non-empty after trimming.
// A route whose Stream field is nil matches any stream value.
// Routes are matched in order; the first match wins.
func SelectRoute(routes []ProviderRoute, api string, stream bool) (ProviderRoute, bool) {
	api = strings.ToLower(strings.TrimSpace(api))
	if api == "" {
		return ProviderRoute{}, false
	}
	for _, route := range routes {
		if strings.ToLower(strings.TrimSpace(route.API)) != api {
			continue
		}
		if route.Stream != nil && *route.Stream != stream {
			continue
		}
		path := strings.TrimSpace(route.Path)
		if path == "" {
			return ProviderRoute{}, false
		}
		out := route
		out.API = strings.ToLower(strings.TrimSpace(out.API))
		out.Path = path
		if route.Stream != nil {
			v := *route.Stream
			out.Stream = &v
		}
		return out, true
	}
	return ProviderRoute{}, false
}

// SelectRequestTransform returns the merged RequestTransform for api and stream.
// cfg may be nil (returns false).
// api is TrimSpace'd and lowercased internally; must be non-empty after trimming for a match.
// defaults are always applied; the first matching entry in Matches is merged on top.
// Returns false when no rules remain after merging.
func SelectRequestTransform(cfg *ProviderRequest, api string, stream bool) (RequestTransform, bool) {
	api = strings.ToLower(strings.TrimSpace(api))
	if cfg == nil || api == "" {
		return RequestTransform{}, false
	}
	defaults := normalizeRequestTransform(cfg.Defaults)
	for _, match := range cfg.Matches {
		matchAPI := strings.ToLower(strings.TrimSpace(match.API))
		if matchAPI != "" && matchAPI != api {
			continue
		}
		if match.Stream != nil && *match.Stream != stream {
			continue
		}
		transform := MergeRequestTransform(defaults, match.Transform)
		if !requestTransformHasRules(transform) {
			return RequestTransform{}, false
		}
		return transform, true
	}
	if !requestTransformHasRules(defaults) {
		return RequestTransform{}, false
	}
	return defaults, true
}

// SelectUsageFacts returns the usage facts for api and stream.
// cfg may be nil (returns nil, false).
// api is TrimSpace'd and lowercased internally; must be non-empty after trimming for a match.
// defaults are prepended to the first matching entry in Matches; returns false when the
// resulting list is empty.
func SelectUsageFacts(cfg *ProviderUsageFacts, api string, stream bool) ([]UsageFact, bool) {
	api = strings.ToLower(strings.TrimSpace(api))
	if cfg == nil || api == "" {
		return nil, false
	}
	defaults := normalizeUsageFactList(cfg.Defaults)
	for _, match := range cfg.Matches {
		matchAPI := strings.ToLower(strings.TrimSpace(match.API))
		if matchAPI != "" && matchAPI != api {
			continue
		}
		if match.Stream != nil && *match.Stream != stream {
			continue
		}
		facts := append(cloneUsageFacts(defaults), normalizeUsageFactList(match.Facts)...)
		if len(facts) == 0 {
			return nil, false
		}
		return facts, true
	}
	if len(defaults) == 0 {
		return nil, false
	}
	return defaults, true
}

// MergeRequestTransform merges override on top of defaults.
// Both are normalized before merging; callers need not pre-normalize.
// ModelMap entries in override add to / overwrite defaults.ModelMap.
// JSONOps, ValidationRules, InlineFiles, and AfterReqMapJSONOps are appended in
// defaults-first order.  ReqMapMode and ModelMap.DefaultExpr from override win when non-empty.
func MergeRequestTransform(defaults, override RequestTransform) RequestTransform {
	base := normalizeRequestTransform(defaults)
	over := normalizeRequestTransform(override)
	out := base
	if len(base.ModelMap.Map) > 0 {
		out.ModelMap.Map = cloneStringMap(base.ModelMap.Map)
	}
	if len(base.JSONOps) > 0 {
		out.JSONOps = append([]JSONOp(nil), base.JSONOps...)
	}
	if len(base.ValidationRules) > 0 {
		out.ValidationRules = append([]RequestValidationRule(nil), base.ValidationRules...)
	}
	if len(base.InlineFiles) > 0 {
		out.InlineFiles = append([]ReqInlineFileRule(nil), base.InlineFiles...)
	}
	if len(base.AfterReqMapJSONOps) > 0 {
		out.AfterReqMapJSONOps = append([]JSONOp(nil), base.AfterReqMapJSONOps...)
	}
	if len(over.ModelMap.Map) > 0 {
		if out.ModelMap.Map == nil {
			out.ModelMap.Map = map[string]string{}
		}
		for k, v := range over.ModelMap.Map {
			out.ModelMap.Map[k] = v
		}
	}
	if strings.TrimSpace(over.ModelMap.DefaultExpr) != "" {
		out.ModelMap.DefaultExpr = strings.TrimSpace(over.ModelMap.DefaultExpr)
	}
	if len(over.JSONOps) > 0 {
		out.JSONOps = append(out.JSONOps, over.JSONOps...)
	}
	if len(over.ValidationRules) > 0 {
		out.ValidationRules = append(out.ValidationRules, over.ValidationRules...)
	}
	if len(over.InlineFiles) > 0 {
		out.InlineFiles = append(out.InlineFiles, over.InlineFiles...)
	}
	if len(over.AfterReqMapJSONOps) > 0 {
		out.AfterReqMapJSONOps = append(out.AfterReqMapJSONOps, over.AfterReqMapJSONOps...)
	}
	if strings.TrimSpace(over.ReqMapMode) != "" {
		out.ReqMapMode = strings.TrimSpace(over.ReqMapMode)
	}
	return normalizeRequestTransform(out)
}

// cloneStringMap returns a shallow copy of in.  Returns nil when in is empty.
func cloneStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// cloneUsageFacts returns a copy of in with Attributes shallow-copied per entry.
// Returns nil when in is empty.
func cloneUsageFacts(in []UsageFact) []UsageFact {
	if len(in) == 0 {
		return nil
	}
	out := make([]UsageFact, 0, len(in))
	for _, fact := range in {
		item := fact
		if len(fact.Attributes) > 0 {
			item.Attributes = cloneStringMap(fact.Attributes)
		}
		out = append(out, item)
	}
	return out
}
