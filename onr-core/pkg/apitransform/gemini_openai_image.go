package apitransform

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/r9s-ai/open-next-router/onr-core/pkg/apitypes"
	"github.com/r9s-ai/open-next-router/onr-core/pkg/jsonutil"
)

// Gemini (Nano Banana) image generation mapping. These builtins replicate the
// relay Go adaptor (internal/channel/adaptor/gemini) so OpenAI-compatible image
// generation requests can be routed to Gemini generateContent through the DSL
// config-file pipeline instead of a provider-specific Go adaptor.

// geminiImageAspectRatios maps OpenAI size values (pixel dimensions or direct
// aspect ratios) to Gemini aspect ratios. Unknown values fall back to "1:1".
var geminiImageAspectRatios = map[string]string{
	"1024x1024": "1:1",
	"1792x1024": "16:9",
	"1024x1792": "9:16",
	"1152x864":  "4:3",
	"864x1152":  "3:4",
	"1248x832":  "3:2",
	"832x1248":  "2:3",
	"1280x1024": "5:4",
	"1024x1280": "4:5",
	"1344x576":  "21:9",
	"1:1":       "1:1",
	"2:3":       "2:3",
	"3:2":       "3:2",
	"3:4":       "3:4",
	"4:3":       "4:3",
	"4:5":       "4:5",
	"5:4":       "5:4",
	"9:16":      "9:16",
	"16:9":      "16:9",
	"21:9":      "21:9",
}

// GeminiModelKind captures the parsed properties of a Gemini model ID that
// drive capability decisions. Parse once with ParseGeminiModelKind and pass
// through; do not re-parse the model string in downstream helpers.
//
// Two distinct naming schemes exist, both resolved to major and minor:
//   - gemini-{major}.{minor}-{variant}: major and minor are the version numbers.
//   - gemini-nano-banana-{major}.*: major is the series version; minor is 0.
//
// major == 0 means the version token is non-numeric or absent. IsGemini
// distinguishes gemini models with an unparseable version from non-gemini models
// where no gemini prefix matched at all. IsModern returns false for major == 0.
type GeminiModelKind struct {
	isGemini bool // true when a gemini- or gemini-nano-banana- prefix was found
	major    int  // major version; 0 when unparseable
	minor    int  // minor version; 0 when absent or unparseable
	isLite   bool // true when the name contains -lite
	isPro    bool // true when the name contains -pro (pro variants have restricted thinking levels)
}

// geminiCodenameMajors maps pure-codename Gemini variants (no numeric version prefix)
// to their implied major version. Used when strconv.Atoi fails on the version token,
// e.g. "gemini-helium" where the suffix is just the codename.
var geminiCodenameMajors = map[string]int{
	"helium": 4,
}

// ParseGeminiModelKind parses model (compared case-insensitively) into a
// GeminiModelKind. model should be the raw upstream model ID, already trimmed.
//
// The version token is extracted by cutting at the first "-" after the prefix,
// then split on the first "." only — only the "major.minor" format is recognised.
// A three-part version like "3.1.1" yields major=3, minor=0 because Atoi("1.1")
// fails; the patch component is silently ignored and minor falls back to 0.
// Pure codenames (e.g. "gemini-helium") are resolved via geminiCodenameMajors;
// unrecognised names leave major=0 and IsModern()=false.
func ParseGeminiModelKind(model string) GeminiModelKind {
	lower := strings.ToLower(model)
	k := GeminiModelKind{
		isLite: strings.Contains(lower, "-lite"),
		isPro:  strings.Contains(lower, "-pro"),
	}
	geminiSuffix, ok := strings.CutPrefix(lower, "gemini-nano-banana-")
	if !ok {
		geminiSuffix, ok = strings.CutPrefix(lower, "gemini-")
	}
	if ok {
		k.isGemini = true
		versionToken, _, _ := strings.Cut(geminiSuffix, "-")
		majorText, minorText, _ := strings.Cut(versionToken, ".")
		k.major, _ = strconv.Atoi(majorText)
		k.minor, _ = strconv.Atoi(minorText)
		if k.major == 0 {
			k.major = geminiCodenameMajors[majorText]
		}
	}
	return k
}

// IsGemini reports whether the model has a gemini or gemini-nano-banana prefix.
// A model can be gemini with major == 0 when the version token is non-numeric.
func (k GeminiModelKind) IsGemini() bool { return k.isGemini }

// Major returns the parsed major version number. 0 means the version is
// unparseable; callers should check IsGemini first to distinguish non-gemini
// models (IsGemini == false) from gemini models with an unknown version.
func (k GeminiModelKind) Major() int { return k.major }

// Minor returns the parsed minor version number, or 0 when absent or unparseable.
func (k GeminiModelKind) Minor() int { return k.minor }

// IsPro reports whether the model name contains -pro. Pro variants of modern Gemini
// models only support LOW and HIGH thinking levels (not MEDIUM).
func (k GeminiModelKind) IsPro() bool { return k.isPro }

// IsModern reports whether the model is a confirmed modern Gemini (major >= 3,
// covering gemini-3+ and nano-banana-3+). Returns false for non-gemini and
// unparseable IDs (major == 0).
func (k GeminiModelKind) IsModern() bool {
	return k.major >= 3
}

// supports4KHighest reports whether 4K is the highest image size the model supports.
// All modern Gemini non-lite variants (major >= 3) support 4K; lite variants are capped at 1K.
func (k GeminiModelKind) supports4KHighest() bool {
	return k.IsModern() && !k.isLite
}

// supports2KHighest reports whether 2K is the highest image size the model supports.
// Gemini 2.5 non-lite models (major == 2, minor >= 5) accept imageConfig with
// imageSize "2K"; lite variants and older Gemini 2.x models are not known to
// accept imageConfig at all.
func (k GeminiModelKind) supports2KHighest() bool {
	return k.major == 2 && k.minor >= 5 && !k.isLite
}

// supportsImageConfig reports whether the model accepts the imageConfig block
// (size and quality parameters). This covers Gemini 3+ and Gemini 2.5 non-lite;
// lite Gemini 2.5 and all older models reject size/quality at validation time.
func (k GeminiModelKind) supportsImageConfig() bool {
	return k.IsModern() || k.supports2KHighest()
}

// geminiImageNormalizeSize lowercases, trims and removes spaces from an OpenAI
// size value so it can be looked up in geminiImageAspectRatios.
func geminiImageNormalizeSize(size string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(size)), " ", "")
}

// geminiImageAspectRatio normalizes an OpenAI size string to a Gemini aspect
// ratio, defaulting to "1:1" when empty or unrecognized.
func geminiImageAspectRatio(size string) string {
	if aspect, ok := geminiImageAspectRatios[geminiImageNormalizeSize(size)]; ok {
		return aspect
	}
	return "1:1"
}

// validateGeminiImageOptions replicates the relay Go adaptor's
// validateGeminiImagePrompt, validateGeminiImageCount,
// validateGeminiImageResponseFormat and validateGeminiImageModelOptions:
// prompt is required, n must be <= 1, response_format "url" is rejected (other
// values pass), and size/quality are model-conditional — modern models accept
// known aspect ratios and standard/hd quality, older models accept neither.
//
// response_format and quality are compared case-insensitively. The Go adaptor
// compares them verbatim, which lets "URL" through and silently downgrades the
// client to b64_json; rejecting it here is a deliberate tightening.
// Rejections carry the Go adaptor's error code and the offending parameter, so
// a client sees the same code on both routes.
func validateGeminiImageOptions(kind GeminiModelKind, prompt, size, quality, responseFormat string, n int) error {
	if prompt == "" {
		return newRequestMappingError(CodeRequestPromptMissing, "prompt", "prompt is required")
	}
	if n > 1 {
		return newRequestMappingError(CodeRequestNOutOfRange, "n", "Gemini image generation only supports n=1")
	}
	if strings.ToLower(responseFormat) == "url" {
		return newRequestMappingError(CodeRequestInvalidParameter, "response_format",
			"response_format 'url' is not supported for this channel")
	}
	normalizedQuality := strings.ToLower(quality)
	// supportsImageConfig covers Gemini 3+ and Gemini 2.5 non-lite; both share
	// the same imageConfig parameter set. Nano-banana 3 also accepts 1:4, 4:1,
	// 1:8, 8:1 aspect ratios not in our map; clients using those get a rejection.
	if kind.supportsImageConfig() {
		if size != "" {
			if _, ok := geminiImageAspectRatios[geminiImageNormalizeSize(size)]; !ok {
				return newRequestMappingError(CodeRequestSizeNotSupported, "size",
					"invalid size/aspect_ratio for Gemini: %s. Supported: 1:1, 16:9, 9:16, 4:3, 3:4, 3:2, 2:3, 5:4, 4:5, 21:9 or equivalent pixel dimensions", size)
			}
		}
		if normalizedQuality != "" && normalizedQuality != "standard" && normalizedQuality != "hd" {
			return newRequestMappingError(CodeRequestInvalidParameter, "quality",
				"invalid quality: %s. Supported: standard, hd", quality)
		}
		return nil
	}
	// Models below Gemini 2.5 (major < 2 or major == 2 with minor < 5) and
	// Gemini 2.5 lite do not accept imageConfig; reject early so the client gets a
	// typed error rather than an opaque upstream failure.
	if size != "" {
		return newRequestMappingError(CodeRequestSizeNotSupported, "size",
			"size/aspect_ratio is not supported for this Gemini model")
	}
	if quality != "" {
		return newRequestMappingError(CodeRequestInvalidParameter, "quality",
			"quality is not supported for this Gemini model")
	}
	return nil
}

// geminiImageSize maps OpenAI quality to a Gemini image size using the
// pre-parsed kind. The OpenAI quality enum has only two values (standard and hd),
// so the mapping selects the highest tier the model supports for hd:
//   - hd + non-lite modern (Gemini 3+)      → 4K
//   - hd + non-lite Gemini 2.5 (minor >= 5) → 2K
//   - hd + lite                             → 1K (lite variants are capped at 1K by the API)
//   - standard (or any other quality)       → 1K
//
// This function is only called after validateGeminiImageOptions succeeds;
// validation rejects Gemini models below 2.5 (major < 2 or major == 2 with
// minor < 5) before reaching here, so the 1K fallback is only reached for
// lite variants of Gemini 2.5+ and Gemini 3+.
//
// Nano-banana 3 supports 8K, but we cap at 4K for hd because the OpenAI
// quality enum has no higher tier; 4K is a reasonable default.
func geminiImageSize(kind GeminiModelKind, quality string) string {
	if strings.ToLower(strings.TrimSpace(quality)) == "hd" {
		if kind.supports4KHighest() {
			return "4K"
		}
		if kind.supports2KHighest() {
			return "2K"
		}
	}
	return "1K"
}

// MapOpenAIImagesToGeminiGenerateContentRequest builds a Gemini generateContent
// request from an OpenAI images.generations request root. It mirrors the relay
// Go adaptor's convertImageRequest: prompt -> contents[].parts[].text,
// n -> candidateCount, and (modern models only) size/quality -> imageConfig plus
// TEXT+IMAGE response modalities. Safety settings are left unset (matching the
// Go default when GeminiSafetySetting is empty); operators can inject them via
// json_ops when needed. It also replicates the adaptor's model-conditional
// validation of size/quality/response_format and returns an error on violation.
func MapOpenAIImagesToGeminiGenerateContentRequest(root apitypes.JSONObject) (*apitypes.ChatRequest, error) {
	model := strings.TrimSpace(jsonutil.CoerceString(root["model"]))
	// The prompt is validated trimmed but forwarded verbatim, so leading or
	// trailing whitespace the caller intended is preserved.
	prompt := jsonutil.CoerceString(root["prompt"])
	size := strings.TrimSpace(jsonutil.CoerceString(root["size"]))
	quality := strings.TrimSpace(jsonutil.CoerceString(root["quality"]))
	responseFormat := strings.TrimSpace(jsonutil.CoerceString(root["response_format"]))
	n := jsonutil.CoerceInt(root["n"])
	kind := ParseGeminiModelKind(model)
	if err := validateGeminiImageOptions(kind, strings.TrimSpace(prompt), size, quality, responseFormat, n); err != nil {
		return nil, err
	}

	req := &apitypes.ChatRequest{
		Contents: []apitypes.ChatContent{
			{Parts: []apitypes.Part{{Text: prompt}}},
		},
	}
	if n > 0 {
		req.GenerationConfig.CandidateCount = n
	}
	if kind.supportsImageConfig() {
		req.GenerationConfig.ResponseModalities = []string{"TEXT", "IMAGE"}
		req.GenerationConfig.ImageConfig = &apitypes.ImageConfig{
			AspectRatio: geminiImageAspectRatio(size),
			ImageSize:   geminiImageSize(kind, quality),
		}
	}
	return req, nil
}

// MapGeminiGenerateContentToOpenAIImagesResponseObject converts a Gemini
// generateContent response object into an OpenAI images response object:
// candidates[].content.parts[].inlineData.data -> data[].b64_json, plus a usage
// block derived from usageMetadata. It mirrors the relay Go adaptor's image
// response handling, including its two "no image produced" failure modes: a
// response with no candidates (typically a safety block) and a response whose
// candidates carry no inline image data both return an *UpstreamResponseError
// rather than a success body with an empty data array.
func MapGeminiGenerateContentToOpenAIImagesResponseObject(root apitypes.JSONObject) (apitypes.JSONObject, error) {
	candidates, _ := root["candidates"].([]any)
	if len(candidates) == 0 {
		return nil, &UpstreamResponseError{
			StatusCode: http.StatusInternalServerError,
			Type:       "server_error",
			Code:       "upstream_no_candidates",
			Message:    "No candidates returned",
		}
	}

	data := make([]any, 0, 2)
	for _, rawCandidate := range candidates {
		candidate, _ := rawCandidate.(map[string]any)
		content, _ := candidate["content"].(map[string]any)
		parts, _ := content["parts"].([]any)
		for _, rawPart := range parts {
			part, _ := rawPart.(map[string]any)
			inline, _ := part["inlineData"].(map[string]any)
			if inline == nil {
				continue
			}
			b64 := jsonutil.CoerceString(inline["data"])
			if b64 == "" {
				continue
			}
			item := apitypes.JSONObject{"b64_json": b64}
			if revised := strings.TrimSpace(jsonutil.CoerceString(part["text"])); revised != "" {
				item["revised_prompt"] = revised
			}
			data = append(data, item)
		}
	}

	if len(data) == 0 {
		return nil, &UpstreamResponseError{
			StatusCode: http.StatusInternalServerError,
			Type:       "server_error",
			Code:       "upstream_no_image",
			Message:    "No image data found in response",
		}
	}

	out := apitypes.JSONObject{
		"created": time.Now().Unix(),
		"data":    data,
	}
	if usageRaw, _ := root["usageMetadata"].(map[string]any); usageRaw != nil {
		if usage, err := mapGeminiImageUsageToOpenAI(usageRaw); err == nil && usage != nil {
			out["usage"] = usage
		}
	}
	return out, nil
}

// mapGeminiImageUsageToOpenAI derives the OpenAI images usage block from Gemini
// usageMetadata. It deliberately does not reuse mapGeminiUsageToOpenAI:
//
//   - output_tokens follows the relay Go adaptor's image accounting
//     (totalTokenCount - promptTokenCount, floored at 0) rather than preferring
//     candidatesTokenCount, so DSL and Go routes bill the same amount for
//     gemini-3 responses that carry thoughts tokens.
//   - input_tokens_details is populated from cachedContentTokenCount and
//     promptTokensDetails IMAGE/TEXT modality counts; meaningful for image edits
//     where the input contains image bytes.
//   - output_tokens_details surfaces candidatesTokensDetails IMAGE and thoughts.
//     Metrics are extracted after resp_map, so anything not copied here is
//     unavailable to usage_fact rules.
//   - field names follow the OpenAI images API convention (input_tokens /
//     output_tokens) rather than the chat.completions convention
//     (prompt_tokens / completion_tokens).
func mapGeminiImageUsageToOpenAI(raw map[string]any) (apitypes.JSONObject, error) {
	if raw == nil {
		return nil, nil
	}
	var usage apitypes.UsageMetadata
	if err := usage.FromMap(raw); err != nil {
		return nil, err
	}
	// toolUsePromptTokenCount is a separate additive input component; include it in
	// input_tokens to match OpenAI semantics where all input tokens are input_tokens.
	inputTokens := usage.PromptTokenCount + usage.ToolUsePromptTokenCount
	outputTokens := usage.TotalTokenCount - inputTokens
	if outputTokens < 0 {
		outputTokens = 0
	}
	out := apitypes.JSONObject{
		"input_tokens":  inputTokens,
		"output_tokens": outputTokens,
		"total_tokens":  usage.TotalTokenCount,
	}
	// input_tokens_details: OpenAI images API defines image_tokens and text_tokens.
	// cached_tokens is not in the OpenAI spec but is included to surface Gemini cache
	// information; image/text are NET (non-cached) so that image+text+cached=input_tokens.
	inputDetails := apitypes.JSONObject{}
	if usage.CachedContentTokenCount > 0 {
		inputDetails["cached_tokens"] = usage.CachedContentTokenCount
	}
	if imageTokens := modalityTokenCount(usage.PromptTokensDetails, "IMAGE") + modalityTokenCount(usage.ToolUsePromptTokensDetails, "IMAGE") - modalityTokenCount(usage.CacheTokensDetails, "IMAGE"); imageTokens > 0 {
		inputDetails["image_tokens"] = imageTokens
	}
	if textTokens := modalityTokenCount(usage.PromptTokensDetails, "TEXT") + modalityTokenCount(usage.ToolUsePromptTokensDetails, "TEXT") - modalityTokenCount(usage.CacheTokensDetails, "TEXT"); textTokens > 0 {
		inputDetails["text_tokens"] = textTokens
	}
	if len(inputDetails) > 0 {
		out["input_tokens_details"] = inputDetails
	}
	// output_tokens_details: OpenAI images API defines image_tokens and text_tokens.
	// reasoning_tokens is not an OpenAI images API spec field, but is included here
	// so usage_fact billing rules can read thoughts tokens from the response map.
	outputDetails := apitypes.JSONObject{}
	if imageTokens := modalityTokenCount(usage.CandidatesTokensDetails, "IMAGE"); imageTokens > 0 {
		outputDetails["image_tokens"] = imageTokens
	}
	if textTokens := modalityTokenCount(usage.CandidatesTokensDetails, "TEXT"); textTokens > 0 {
		outputDetails["text_tokens"] = textTokens
	}
	if usage.ThoughtsTokenCount > 0 {
		outputDetails["reasoning_tokens"] = usage.ThoughtsTokenCount
	}
	if len(outputDetails) > 0 {
		out["output_tokens_details"] = outputDetails
	}
	return out, nil
}

// modalityTokenCount returns the token count of the first entry matching the
// given modality, or 0 when absent.
func modalityTokenCount(details []apitypes.ModalityTokenCount, modality string) int {
	for _, detail := range details {
		if strings.EqualFold(detail.Modality, modality) {
			return detail.TokenCount
		}
	}
	return 0
}
