package logx

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ColorizeStatusWith formats an HTTP status code as a string, optionally
// wrapping it in ANSI color codes. status is any integer (no bounds required).
func ColorizeStatusWith(status int, color bool) string {
	if !color {
		return fmt.Sprintf("%d", status)
	}
	// ANSI colors
	const (
		reset  = "\x1b[0m"
		red    = "\x1b[31m"
		green  = "\x1b[32m"
		yellow = "\x1b[33m"
		cyan   = "\x1b[36m"
	)
	switch {
	case status >= 200 && status < 300:
		return green + fmt.Sprintf("%d", status) + reset
	case status >= 300 && status < 400:
		return cyan + fmt.Sprintf("%d", status) + reset
	case status >= 400 && status < 500:
		return yellow + fmt.Sprintf("%d", status) + reset
	default:
		return red + fmt.Sprintf("%d", status) + reset
	}
}

// FormatRequestLineWithColor builds the default ONR access-log line.
// clientIP and method are TrimSpace'd internally; raw values are accepted.
// fields may be nil or empty. path is used verbatim.
func FormatRequestLineWithColor(
	ts time.Time,
	status int,
	latency time.Duration,
	clientIP string,
	method string,
	path string,
	fields map[string]any,
	color bool,
) string {
	base := fmt.Sprintf(
		`[ONR] %s | %s | %s | %s | %s %q`,
		ts.Format("2006/01/02 - 15:04:05"),
		ColorizeStatusWith(status, color),
		latency.String(),
		strings.TrimSpace(clientIP),
		strings.TrimSpace(method),
		path,
	)
	extra := formatFields(fields)
	if extra == "" {
		return base
	}
	return base + " | " + extra
}

// formatFields serializes the access-log extra fields map to a space-separated
// key=value string in a canonical order. fields may be nil.
func formatFields(fields map[string]any) string {
	if len(fields) == 0 {
		return ""
	}

	keys := make([]string, 0, len(fields))
	extraKeys := make([]string, 0, len(fields))
	for k := range fields {
		if _, ok := tokenFieldKeys[k]; ok {
			continue
		}
		if _, ok := leadingAccessFieldKeys[k]; ok {
			continue
		}
		if _, ok := fixedAccessFieldKeys[k]; ok {
			keys = append(keys, k)
			continue
		}
		extraKeys = append(extraKeys, k)
	}
	sort.Strings(keys)
	sort.Strings(extraKeys)

	parts := make([]string, 0, len(fields))
	appendIfPresent := func(k string) {
		v, ok := fields[k]
		if !ok || v == nil {
			return
		}
		if _, isToken := tokenFieldKeys[k]; isToken {
			switch t := v.(type) {
			case int:
				if t == 0 {
					return
				}
			case int64:
				if t == 0 {
					return
				}
			case float64:
				if t == 0 {
					return
				}
			}
		}
		switch t := v.(type) {
		case string:
			if strings.TrimSpace(t) == "" {
				return
			}
			parts = append(parts, fmt.Sprintf("%s=%s", k, t))
		case float64:
			s := strings.TrimSpace(strconv.FormatFloat(t, 'f', 12, 64))
			s = strings.TrimRight(s, "0")
			s = strings.TrimRight(s, ".")
			if s == "" || s == "-" {
				s = "0"
			}
			parts = append(parts, fmt.Sprintf("%s=%s", k, s))
		default:
			s := strings.TrimSpace(fmt.Sprintf("%v", v))
			if s == "" || s == "<nil>" {
				return
			}
			parts = append(parts, fmt.Sprintf("%s=%s", k, s))
		}
	}

	for _, k := range leadingAccessFieldOrder {
		appendIfPresent(k)
	}
	for _, k := range keys {
		appendIfPresent(k)
	}
	for _, k := range extraKeys {
		appendIfPresent(k)
	}

	// Keep token usage fields at the end for readability.
	for _, k := range trailingTokenFieldOrder {
		appendIfPresent(k)
	}
	return strings.Join(parts, " ")
}
