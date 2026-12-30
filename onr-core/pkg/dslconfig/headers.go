package dslconfig

import (
	"net/http"
	"strings"

	"github.com/r9s-ai/open-next-router/onr-core/pkg/dslmeta"
)

type ProviderHeaders struct {
	Defaults PhaseHeaders
	Matches  []MatchHeaders
}

type MatchHeaders struct {
	API    string
	Stream *bool

	Headers PhaseHeaders
}

type HeaderValueFilterRule struct {
	Name      string
	Patterns  []string
	Separator string
}

type PhaseHeaders struct {
	Auth     []HeaderOp
	Request  []HeaderOp
	OAuth    OAuthConfig
	AWSSigV4 bool
}

type HeaderOp struct {
	Op string

	NameExpr  string
	ValueExpr string
	Patterns  []string
	Separator string
}

// Apply requires a non-nil meta, a valid ProviderHeaders receiver, and a non-nil dstHdr.
func (p *ProviderHeaders) Apply(meta *dslmeta.Meta, srcHdr http.Header, dstHdr http.Header) {
	if dstHdr == nil {
		return
	}
	phase, ok := p.Effective(meta)
	if !ok {
		return
	}
	for _, op := range append(append([]HeaderOp(nil), phase.Auth...), phase.Request...) {
		name := strings.TrimSpace(evalStringExpr(op.NameExpr, meta))
		switch op.Op {
		case "header_set":
			if name == "" {
				continue
			}
			dstHdr.Set(name, evalStringExpr(op.ValueExpr, meta))
		case "header_del":
			if name == "" {
				continue
			}
			dstHdr.Del(name)
		case "header_pass":
			if name == "" || srcHdr == nil {
				continue
			}
			values := srcHdr.Values(name)
			if len(values) == 0 {
				continue
			}
			dstHdr.Del(name)
			for _, value := range values {
				dstHdr.Add(name, value)
			}
		case "header_filter_values":
			applyHeaderValueFilterRule(dstHdr, HeaderValueFilterRule{
				Name:      name,
				Patterns:  append([]string(nil), op.Patterns...),
				Separator: op.Separator,
			})
		case "header_keep_values":
			applyHeaderValueKeepRule(dstHdr, HeaderValueFilterRule{
				Name:      name,
				Patterns:  append([]string(nil), op.Patterns...),
				Separator: op.Separator,
			})
		}
	}
}

// Effective requires a non-nil meta and a valid ProviderHeaders receiver.
func (p *ProviderHeaders) Effective(meta *dslmeta.Meta) (*PhaseHeaders, bool) {
	api := strings.TrimSpace(meta.API)
	if api == "" {
		return nil, false
	}

	out := PhaseHeaders{
		Auth:     append([]HeaderOp(nil), p.Defaults.Auth...),
		Request:  append([]HeaderOp(nil), p.Defaults.Request...),
		OAuth:    p.Defaults.OAuth,
		AWSSigV4: p.Defaults.AWSSigV4,
	}

	if m, ok := p.selectMatch(api, meta.IsStream); ok {
		out.Auth = append(out.Auth, m.Headers.Auth...)
		out.Request = append(out.Request, m.Headers.Request...)
		out.OAuth = out.OAuth.Merge(m.Headers.OAuth)
		out.AWSSigV4 = out.AWSSigV4 || m.Headers.AWSSigV4
	}
	return &out, true
}

// UsesAWSSigV4 reports whether the selected phase declares AWS SigV4 auth.
// p must not be nil.
func (p *ProviderHeaders) UsesAWSSigV4(meta *dslmeta.Meta) bool {
	phase, ok := p.Effective(meta)
	return ok && phase.AWSSigV4
}

// UsesOAuthMode requires a non-nil meta for selecting the effective header phase.
func (p *ProviderHeaders) UsesOAuthMode(meta *dslmeta.Meta, mode string) bool {
	phase, ok := p.Effective(meta)
	if !ok {
		return false
	}
	resolved, ok := phase.OAuth.Resolve(meta)
	if !ok {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(resolved.Mode), strings.TrimSpace(mode))
}

// UsesGoogleServiceAccountOAuth reports whether the selected phase uses Google service account OAuth.
// p must not be nil.
func (p *ProviderHeaders) UsesGoogleServiceAccountOAuth(meta *dslmeta.Meta) bool {
	return p.UsesOAuthMode(meta, oauthModeGoogleSA)
}

func (p *ProviderHeaders) selectMatch(api string, stream bool) (MatchHeaders, bool) {
	for _, m := range p.Matches {
		if m.API != "" && m.API != api {
			continue
		}
		if m.Stream != nil && *m.Stream != stream {
			continue
		}
		return m, true
	}
	return MatchHeaders{}, false
}

func applyHeaderValueKeepRule(hdr http.Header, rule HeaderValueFilterRule) {
	applyHeaderValueRule(hdr, rule, true)
}

func applyHeaderValueFilterRule(hdr http.Header, rule HeaderValueFilterRule) {
	applyHeaderValueRule(hdr, rule, false)
}

// applyHeaderValueRule filters values of a header in place. When keepMatching
// is true, only items that match a pattern are kept (allowlist); when false,
// items that match are removed (denylist).
func applyHeaderValueRule(hdr http.Header, rule HeaderValueFilterRule, keepMatching bool) {
	name := strings.TrimSpace(rule.Name)
	if name == "" {
		return
	}
	values := hdr.Values(name)
	if len(values) == 0 {
		return
	}
	items := splitHeaderValues(values, rule.Separator)
	if len(items) == 0 {
		hdr.Del(name)
		return
	}
	kept := items[:0]
	for _, item := range items {
		if matchesAnyHeaderValuePattern(item, rule.Patterns) == keepMatching {
			kept = append(kept, item)
		}
	}
	if len(kept) == 0 {
		hdr.Del(name)
		return
	}
	hdr.Set(name, strings.Join(kept, headerValueJoinSeparator(rule.Separator)))
}

func splitHeaderValues(values []string, separator string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		out = append(out, splitHeaderValueItems(value, separator)...)
	}
	return out
}

func splitHeaderValueItems(raw, separator string) []string {
	sep := separator
	if strings.TrimSpace(sep) == "" {
		sep = ","
	}
	parts := strings.Split(raw, sep)
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		item := strings.TrimSpace(part)
		if item == "" {
			continue
		}
		out = append(out, item)
	}
	return out
}

func headerValueJoinSeparator(separator string) string {
	sep := separator
	if strings.TrimSpace(sep) == "" || sep == "," {
		return ", "
	}
	return sep + " "
}

func matchesAnyHeaderValuePattern(value string, patterns []string) bool {
	for _, pattern := range patterns {
		if wildcardMatch(pattern, value) {
			return true
		}
	}
	return false
}

func wildcardMatch(pattern, value string) bool {
	if pattern == "" {
		return value == ""
	}
	if pattern == "*" {
		return true
	}
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return value == pattern
	}
	pos := 0
	if parts[0] != "" {
		if !strings.HasPrefix(value, parts[0]) {
			return false
		}
		pos = len(parts[0])
	}
	for i := 1; i < len(parts)-1; i++ {
		part := parts[i]
		if part == "" {
			continue
		}
		idx := strings.Index(value[pos:], part)
		if idx < 0 {
			return false
		}
		pos += idx + len(part)
	}
	last := parts[len(parts)-1]
	if last == "" {
		return true
	}
	if len(parts) == 2 && parts[0] == "" {
		return strings.HasSuffix(value, last)
	}
	return strings.HasSuffix(value, last) && pos <= len(value)-len(last)
}
