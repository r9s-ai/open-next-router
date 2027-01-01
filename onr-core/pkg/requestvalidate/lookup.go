package requestvalidate

import (
	"net/http"
	"net/url"
)

// lookupBody walks the parsed JSON object root along pre-parsed path parts.
// root must be non-nil; parts must be non-empty (pre-parsed from the DSL config path).
// It copies no intermediate objects; a non-object intermediate value counts as missing.
func lookupBody(root map[string]any, parts []string) (any, bool) {
	cur := root
	for i := 0; i < len(parts)-1; i++ {
		next, ok := cur[parts[i]]
		if !ok {
			return nil, false
		}
		m, ok := next.(map[string]any)
		if !ok {
			return nil, false
		}
		cur = m
	}
	value, ok := cur[parts[len(parts)-1]]
	return value, ok
}

// lookupHeader indexes headers by the pre-canonicalized name, avoiding the
// per-request canonicalization Header.Get would perform.
// headers may be nil (returns nil, false); canonicalName must already be in canonical MIME format.
func lookupHeader(headers http.Header, canonicalName string) (any, bool) {
	if headers == nil {
		return nil, false
	}
	values, ok := headers[canonicalName]
	if !ok || len(values) == 0 {
		return nil, false
	}
	return values[0], true
}

// lookupQuery returns the first value for name from the parsed query string.
// query may be nil (returns nil, false); name is the raw query parameter name (not normalized).
func lookupQuery(query url.Values, name string) (any, bool) {
	values, ok := query[name]
	if !ok || len(values) == 0 {
		return nil, false
	}
	return values[0], true
}
