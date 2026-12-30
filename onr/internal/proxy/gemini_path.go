package proxy

import (
	"strings"
)

// parseGeminiModelFromPath extracts the model name from a Gemini native URL path.
// Expected format: "/v1beta/models/{model}:{action}".
// path is TrimSpace'd internally; raw values are accepted.
// Returns ("", false) when the path does not match the expected format.
func parseGeminiModelFromPath(path string) (model string, ok bool) {
	p := strings.TrimSpace(path)
	// /v1beta/models/{model}:{action}
	const prefix = "/v1beta/models/"
	if !strings.HasPrefix(p, prefix) {
		return "", false
	}
	rest := strings.TrimPrefix(p, prefix)
	// rest: {model}:{action}
	parts := strings.SplitN(rest, ":", 2)
	if len(parts) != 2 {
		return "", false
	}
	model = strings.TrimSpace(parts[0])
	if model == "" {
		return "", false
	}
	return model, true
}

// replaceGeminiModelInPath replaces the model segment in a Gemini native URL path.
// pathWithQuery must start with "/v1beta/models/"; returns ("", false) otherwise.
// newModel is TrimSpace'd internally; raw values are accepted.
func replaceGeminiModelInPath(pathWithQuery string, newModel string) (string, bool) {
	p := strings.TrimSpace(pathWithQuery)
	const prefix = "/v1beta/models/"
	if !strings.HasPrefix(p, prefix) {
		return "", false
	}
	rest := strings.TrimPrefix(p, prefix)
	parts := strings.SplitN(rest, ":", 2)
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" {
		return "", false
	}
	return prefix + strings.TrimSpace(newModel) + ":" + parts[1], true
}
