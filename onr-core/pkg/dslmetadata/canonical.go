package dslmetadata

import "encoding/json"

// CanonicalJSON serializes v to JSON using the standard library's deterministic
// field ordering (struct tag order).  v must be JSON-serializable; nil is valid.
func CanonicalJSON(v any) ([]byte, error) {
	return json.Marshal(v)
}

// EqualCanonical reports whether a and b have the same canonical JSON
// representation.  Returns false when either value fails to marshal.
// a and b may be nil.
func EqualCanonical(a, b any) bool {
	left, err := CanonicalJSON(a)
	if err != nil {
		return false
	}
	right, err := CanonicalJSON(b)
	if err != nil {
		return false
	}
	return string(left) == string(right)
}
