package apitypes

import "fmt"

type FromMapper interface {
	FromMap(map[string]any) error
}

type ToMapper interface {
	ToMap() (map[string]any, error)
}

// toInt64 converts a numeric any value to int64.
// v must be one of int, int8, int16, int32, int64, float32, or float64;
// any other type returns an error.
func toInt64(v any) (int64, error) {
	switch n := v.(type) {
	case int:
		return int64(n), nil
	case int8:
		return int64(n), nil
	case int16:
		return int64(n), nil
	case int32:
		return int64(n), nil
	case int64:
		return n, nil
	case float64:
		return int64(n), nil
	case float32:
		return int64(n), nil
	default:
		return 0, fmt.Errorf("expected numeric value, got %T", v)
	}
}

// toFloat64 converts a numeric any value to float64.
// v must be one of int, int8, int16, int32, int64, float32, or float64;
// any other type returns an error.
func toFloat64(v any) (float64, error) {
	switch n := v.(type) {
	case int:
		return float64(n), nil
	case int8:
		return float64(n), nil
	case int16:
		return float64(n), nil
	case int32:
		return float64(n), nil
	case int64:
		return float64(n), nil
	case float32:
		return float64(n), nil
	case float64:
		return n, nil
	default:
		return 0, fmt.Errorf("expected numeric value, got %T", v)
	}
}

// mapValue returns the value and presence flag for key in m.
// m may be nil (returns nil, false).
func mapValue(m map[string]any, key string) (any, bool) {
	v, ok := m[key]
	return v, ok
}

// stringValue returns the string value at key in m.
// Returns ("", nil) if key is absent or the value is nil.
// Returns an error if the value is present but not a string.
func stringValue(m map[string]any, key string) (string, error) {
	v, ok := m[key]
	if !ok || v == nil {
		return "", nil
	}
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("%s must be string, got %T", key, v)
	}
	return s, nil
}

// intValue returns the integer value at key in m.
// Returns (0, nil) if key is absent or the value is nil.
// Returns an error if the value is present but not numeric.
func intValue(m map[string]any, key string) (int, error) {
	v, ok := m[key]
	if !ok || v == nil {
		return 0, nil
	}
	n, err := toInt64(v)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	return int(n), nil
}

// floatValue returns the float64 value at key in m.
// Returns (0, nil) if key is absent or the value is nil.
// Returns an error if the value is present but not numeric.
func floatValue(m map[string]any, key string) (float64, error) {
	v, ok := m[key]
	if !ok || v == nil {
		return 0, nil
	}
	n, err := toFloat64(v)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	return n, nil
}

// boolValue returns the bool value at key in m.
// Returns (false, nil) if key is absent or the value is nil.
// Returns an error if the value is present but not a bool.
func boolValue(m map[string]any, key string) (bool, error) {
	v, ok := m[key]
	if !ok || v == nil {
		return false, nil
	}
	b, ok := v.(bool)
	if !ok {
		return false, fmt.Errorf("%s must be bool, got %T", key, v)
	}
	return b, nil
}

// intPtrValue returns a pointer to the integer value at key in m.
// Returns (nil, nil) if key is absent or the value is nil.
// Returns an error if the value is present but not numeric.
func intPtrValue(m map[string]any, key string) (*int, error) {
	if _, ok := m[key]; !ok || m[key] == nil {
		return nil, nil
	}
	v, err := intValue(m, key)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// floatPtrValue returns a pointer to the float64 value at key in m.
// Returns (nil, nil) if key is absent or the value is nil.
// Returns an error if the value is present but not numeric.
func floatPtrValue(m map[string]any, key string) (*float64, error) {
	if _, ok := m[key]; !ok || m[key] == nil {
		return nil, nil
	}
	v, err := floatValue(m, key)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// boolPtrValue returns a pointer to the bool value at key in m.
// Returns (nil, nil) if key is absent or the value is nil.
// Returns an error if the value is present but not a bool.
func boolPtrValue(m map[string]any, key string) (*bool, error) {
	if _, ok := m[key]; !ok || m[key] == nil {
		return nil, nil
	}
	v, err := boolValue(m, key)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// stringPtrValue returns a pointer to the string value at key in m.
// Returns (nil, nil) if key is absent or the value is nil.
// Returns an error if the value is present but not a string.
func stringPtrValue(m map[string]any, key string) (*string, error) {
	if _, ok := m[key]; !ok || m[key] == nil {
		return nil, nil
	}
	v, err := stringValue(m, key)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// stringSliceValue returns the []string value at key in m.
// Returns (nil, nil) if key is absent or the value is nil.
// Accepts []string or []any (each element must be string); returns an error otherwise.
func stringSliceValue(m map[string]any, key string) ([]string, error) {
	v, ok := m[key]
	if !ok || v == nil {
		return nil, nil
	}
	switch items := v.(type) {
	case []string:
		out := make([]string, len(items))
		copy(out, items)
		return out, nil
	case []any:
		out := make([]string, 0, len(items))
		for _, item := range items {
			s, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("%s item must be string, got %T", key, item)
			}
			out = append(out, s)
		}
		return out, nil
	default:
		return nil, fmt.Errorf("%s must be []string or []any, got %T", key, v)
	}
}

// intSliceValue returns the []int value at key in m.
// Returns (nil, nil) if key is absent or the value is nil.
// value must be []any whose elements are numeric; returns an error otherwise.
func intSliceValue(m map[string]any, key string) ([]int, error) {
	v, ok := m[key]
	if !ok || v == nil {
		return nil, nil
	}
	items, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("%s must be []any, got %T", key, v)
	}
	out := make([]int, 0, len(items))
	for _, item := range items {
		n, err := toInt64(item)
		if err != nil {
			return nil, fmt.Errorf("%s item: %w", key, err)
		}
		out = append(out, int(n))
	}
	return out, nil
}

// mapStringAnyValue returns a shallow copy of the map[string]any at key in m.
// Returns (nil, nil) if key is absent or the value is nil.
// Returns an error if the value is present but not a map[string]any.
func mapStringAnyValue(m map[string]any, key string) (map[string]any, error) {
	v, ok := m[key]
	if !ok || v == nil {
		return nil, nil
	}
	mv, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s must be map[string]any, got %T", key, v)
	}
	out := make(map[string]any, len(mv))
	for k, item := range mv {
		out[k] = item
	}
	return out, nil
}

// mapStringStringValue returns a map[string]string from the map at key in m.
// Returns (nil, nil) if key is absent or the value is nil.
// Returns an error if the value is not a map[string]any or any value is not a string.
func mapStringStringValue(m map[string]any, key string) (map[string]string, error) {
	v, ok := m[key]
	if !ok || v == nil {
		return nil, nil
	}
	mv, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s must be map[string]any, got %T", key, v)
	}
	out := make(map[string]string, len(mv))
	for k, item := range mv {
		s, ok := item.(string)
		if !ok {
			return nil, fmt.Errorf("%s[%s] must be string, got %T", key, k, item)
		}
		out[k] = s
	}
	return out, nil
}

// mapStringFloat64Value returns a map[string]float64 from the map at key in m.
// Returns (nil, nil) if key is absent or the value is nil.
// Returns an error if the value is not a map[string]any or any value is not numeric.
func mapStringFloat64Value(m map[string]any, key string) (map[string]float64, error) {
	v, ok := m[key]
	if !ok || v == nil {
		return nil, nil
	}
	mv, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s must be map[string]any, got %T", key, v)
	}
	out := make(map[string]float64, len(mv))
	for k, item := range mv {
		n, err := toFloat64(item)
		if err != nil {
			return nil, fmt.Errorf("%s[%s]: %w", key, k, err)
		}
		out[k] = n
	}
	return out, nil
}

// mapStringAnySliceValue returns a shallow-copied []map[string]any.
// It copies each top-level map entry, but does not deep-copy nested maps/slices.
func mapStringAnySliceValue(m map[string]any, key string) ([]map[string]any, error) {
	v, ok := m[key]
	if !ok || v == nil {
		return nil, nil
	}
	items, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("%s must be []any, got %T", key, v)
	}
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		mv, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s item must be map[string]any, got %T", key, item)
		}
		copied := make(map[string]any, len(mv))
		for k, v := range mv {
			copied[k] = v
		}
		out = append(out, copied)
	}
	return out, nil
}

// mapListValue returns a shallow-copied []map[string]any.
// It copies each top-level map entry, but does not deep-copy nested maps/slices.
func mapListValue(m map[string]any, key string) ([]map[string]any, error) {
	v, ok := m[key]
	if !ok || v == nil {
		return nil, nil
	}
	items, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("%s must be []any, got %T", key, v)
	}
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		mv, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("%s item must be map[string]any, got %T", key, item)
		}
		copied := make(map[string]any, len(mv))
		for k, v := range mv {
			copied[k] = v
		}
		out = append(out, copied)
	}
	return out, nil
}

// setMapString sets out[key] = value only when value is non-empty.
// out must be non-nil.
func setMapString(out map[string]any, key, value string) {
	if value != "" {
		out[key] = value
	}
}

// setMapInt sets out[key] = value only when value is non-zero.
// out must be non-nil.
func setMapInt(out map[string]any, key string, value int) {
	if value != 0 {
		out[key] = value
	}
}

// setMapBool sets out[key] = value only when value is true.
// out must be non-nil.
func setMapBool(out map[string]any, key string, value bool) {
	if value {
		out[key] = value
	}
}

// setMapStringSlice sets out[key] to a []any copy of value only when value is non-empty.
// out must be non-nil.
func setMapStringSlice(out map[string]any, key string, value []string) {
	if len(value) > 0 {
		items := make([]any, 0, len(value))
		for _, item := range value {
			items = append(items, item)
		}
		out[key] = items
	}
}
