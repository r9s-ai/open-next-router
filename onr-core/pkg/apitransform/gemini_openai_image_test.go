package apitransform

import (
	"errors"
	"net/http"
	"testing"

	"github.com/r9s-ai/open-next-router/onr-core/pkg/apitypes"
)

func TestParseGeminiModelKind(t *testing.T) {
	cases := []struct {
		model             string
		isGemini          bool
		major             int
		minor             int
		isModern          bool
		supports4KHighest bool
		supports2KHighest bool
	}{
		// Standard versioned models
		{"gemini-3-flash", true, 3, 0, true, true, false},
		{"gemini-3-pro", true, 3, 0, true, true, false},
		{"gemini-3.0-flash", true, 3, 0, true, true, false},
		{"gemini-3.1-flash", true, 3, 1, true, true, false},
		{"gemini-3.1-flash-lite", true, 3, 1, true, false, false}, // lite caps at 1K
		{"gemini-2.5-pro", true, 2, 5, false, false, true},        // 2.5 non-lite supports 2K
		{"gemini-2.5-flash", true, 2, 5, false, false, true},
		{"gemini-2.5-flash-image", true, 2, 5, false, false, true},
		{"gemini-2.5-flash-lite", true, 2, 5, false, false, false}, // lite variant: no 2K
		{"gemini-2.0-flash", true, 2, 0, false, false, false},
		{"gemini-1.5-pro", true, 1, 5, false, false, false},

		// nano-banana scheme
		{"gemini-nano-banana-3", true, 3, 0, true, true, false},
		{"gemini-nano-banana-3-lite", true, 3, 0, true, false, false},
		{"gemini-nano-banana-2", true, 2, 0, false, false, false},

		// Gemini 4 (neon/hydrogen/helium are XHIGH-capable, carbon is not — all parse identically here)
		{"gemini-4-neon", true, 4, 0, true, true, false},
		{"gemini-4-carbon", true, 4, 0, true, true, false},
		{"gemini-4-hydrogen", true, 4, 0, true, true, false},
		{"gemini-4-lite", true, 4, 0, true, false, false},

		// Pure codenames resolved via geminiCodenameMajors
		{"gemini-helium", true, 4, 0, true, true, false}, // helium maps to major=4

		// Unknown / non-numeric version — IsGemini true but major=0, not modern
		{"gemini-future", true, 0, 0, false, false, false},
		{"gemini-ultra", true, 0, 0, false, false, false},

		// Three-part version: patch component causes minor to drop to 0
		{"gemini-3.1.1", true, 3, 0, true, true, false},
		{"gemini-3.1.1-flash", true, 3, 0, true, true, false},
		{"gemini-2.5.1-pro", true, 2, 0, false, false, false}, // minor falls back to 0 (Atoi("5.1") fails)

		// Non-gemini models
		{"gpt-4o", false, 0, 0, false, false, false},
		{"claude-3-opus", false, 0, 0, false, false, false},
		{"", false, 0, 0, false, false, false},

		// Case-insensitive
		{"Gemini-3-Flash", true, 3, 0, true, true, false},
		{"GEMINI-NANO-BANANA-3", true, 3, 0, true, true, false},
	}
	for _, tc := range cases {
		t.Run(tc.model, func(t *testing.T) {
			k := ParseGeminiModelKind(tc.model)
			if k.IsGemini() != tc.isGemini {
				t.Errorf("IsGemini got %v want %v", k.IsGemini(), tc.isGemini)
			}
			if k.Major() != tc.major {
				t.Errorf("Major got %d want %d", k.Major(), tc.major)
			}
			if k.Minor() != tc.minor {
				t.Errorf("Minor got %d want %d", k.Minor(), tc.minor)
			}
			if k.IsModern() != tc.isModern {
				t.Errorf("IsModern got %v want %v", k.IsModern(), tc.isModern)
			}
			if k.supports4KHighest() != tc.supports4KHighest {
				t.Errorf("supports4KHighest got %v want %v", k.supports4KHighest(), tc.supports4KHighest)
			}
			if k.supports2KHighest() != tc.supports2KHighest {
				t.Errorf("supports2KHighest got %v want %v", k.supports2KHighest(), tc.supports2KHighest)
			}
		})
	}
}

func TestMapOpenAIImagesToGeminiGenerateContentRequest_Gemini3(t *testing.T) {
	root := apitypes.JSONObject{
		"model":   "gemini-3-pro-image",
		"prompt":  "a red fox",
		"n":       float64(1),
		"size":    "1792x1024",
		"quality": "hd",
	}
	req, err := MapOpenAIImagesToGeminiGenerateContentRequest(root)
	if err != nil {
		t.Fatalf("map request: %v", err)
	}

	if len(req.Contents) != 1 || len(req.Contents[0].Parts) != 1 || req.Contents[0].Parts[0].Text != "a red fox" {
		t.Fatalf("prompt not mapped to contents[].parts[].text: %#v", req.Contents)
	}
	if req.GenerationConfig.CandidateCount != 1 {
		t.Fatalf("candidateCount got %d want 1", req.GenerationConfig.CandidateCount)
	}
	if got := req.GenerationConfig.ResponseModalities; len(got) != 2 || got[0] != "TEXT" || got[1] != "IMAGE" {
		t.Fatalf("responseModalities got %#v want [TEXT IMAGE]", got)
	}
	if req.GenerationConfig.ImageConfig == nil {
		t.Fatalf("imageConfig nil for gemini-3")
	}
	// 1792x1024 -> 16:9; hd + gemini-3-pro-image -> 4K
	if req.GenerationConfig.ImageConfig.AspectRatio != "16:9" {
		t.Fatalf("aspectRatio got %q want 16:9", req.GenerationConfig.ImageConfig.AspectRatio)
	}
	if req.GenerationConfig.ImageConfig.ImageSize != "4K" {
		t.Fatalf("imageSize got %q want 4K", req.GenerationConfig.ImageConfig.ImageSize)
	}

	// ToMap 产出 Gemini camelCase 键
	m, err := req.ToMap()
	if err != nil {
		t.Fatalf("ToMap: %v", err)
	}
	cfg, _ := m["generationConfig"].(map[string]any)
	if cfg == nil {
		t.Fatalf("expected generationConfig key, got %#v", m)
	}
	ic, _ := cfg["imageConfig"].(map[string]any)
	if ic == nil || ic["aspectRatio"] != "16:9" || ic["imageSize"] != "4K" {
		t.Fatalf("imageConfig json shape wrong: %#v", cfg["imageConfig"])
	}
}

// Gemini 2.0 and older models that do not accept imageConfig.
func TestMapOpenAIImagesToGeminiGenerateContentRequest_OlderGemini(t *testing.T) {
	root := apitypes.JSONObject{
		"model":  "gemini-2.0-flash-image",
		"prompt": "a blue whale",
	}
	req, err := MapOpenAIImagesToGeminiGenerateContentRequest(root)
	if err != nil {
		t.Fatalf("map request: %v", err)
	}
	// Pre-2.5 models do not accept imageConfig / responseModalities.
	if req.GenerationConfig.ImageConfig != nil {
		t.Fatalf("gemini-2.0 should not set imageConfig, got %#v", req.GenerationConfig.ImageConfig)
	}
	if len(req.GenerationConfig.ResponseModalities) != 0 {
		t.Fatalf("gemini-2.0 should not set responseModalities, got %#v", req.GenerationConfig.ResponseModalities)
	}
	// n 缺省不设置 candidateCount
	if req.GenerationConfig.CandidateCount != 0 {
		t.Fatalf("candidateCount got %d want 0", req.GenerationConfig.CandidateCount)
	}
}

// Gemini 2.5 non-lite supports imageConfig with imageSize "2K".
func TestMapOpenAIImagesToGeminiGenerateContentRequest_Gemini25(t *testing.T) {
	root := apitypes.JSONObject{
		"model":   "gemini-2.5-flash-image",
		"prompt":  "a blue whale",
		"size":    "1792x1024",
		"quality": "hd",
	}
	req, err := MapOpenAIImagesToGeminiGenerateContentRequest(root)
	if err != nil {
		t.Fatalf("map request: %v", err)
	}
	if req.GenerationConfig.ImageConfig == nil {
		t.Fatalf("gemini-2.5-flash-image should set imageConfig")
	}
	if req.GenerationConfig.ImageConfig.AspectRatio != "16:9" {
		t.Fatalf("aspectRatio got %q want 16:9", req.GenerationConfig.ImageConfig.AspectRatio)
	}
	// hd + non-lite Gemini 2.5 → 2K
	if req.GenerationConfig.ImageConfig.ImageSize != "2K" {
		t.Fatalf("imageSize got %q want 2K", req.GenerationConfig.ImageConfig.ImageSize)
	}
	if got := req.GenerationConfig.ResponseModalities; len(got) != 2 || got[0] != "TEXT" || got[1] != "IMAGE" {
		t.Fatalf("responseModalities got %#v want [TEXT IMAGE]", got)
	}
}

func TestMapOpenAIImagesToGeminiGenerateContentRequest_NanoBanana3(t *testing.T) {
	root := apitypes.JSONObject{
		"model":   "gemini-nano-banana-3",
		"prompt":  "a mountain lake",
		"n":       float64(1),
		"size":    "1792x1024",
		"quality": "hd",
	}
	req, err := MapOpenAIImagesToGeminiGenerateContentRequest(root)
	if err != nil {
		t.Fatalf("map request: %v", err)
	}
	if got := req.GenerationConfig.ResponseModalities; len(got) != 2 || got[0] != "TEXT" || got[1] != "IMAGE" {
		t.Fatalf("responseModalities got %#v want [TEXT IMAGE]", got)
	}
	if req.GenerationConfig.ImageConfig == nil {
		t.Fatalf("imageConfig nil for gemini-nano-banana-3")
	}
	// 1792x1024 -> 16:9; hd + non-lite nano-banana-3 -> 4K
	if req.GenerationConfig.ImageConfig.AspectRatio != "16:9" {
		t.Fatalf("aspectRatio got %q want 16:9", req.GenerationConfig.ImageConfig.AspectRatio)
	}
	if req.GenerationConfig.ImageConfig.ImageSize != "4K" {
		t.Fatalf("imageSize got %q want 4K", req.GenerationConfig.ImageConfig.ImageSize)
	}
}

func TestMapOpenAIImagesToGeminiGenerateContentRequest_FlashImage4K(t *testing.T) {
	// gemini-3.1-flash-image (non-lite Gemini 3) supports 4K
	root := apitypes.JSONObject{
		"model":   "gemini-3.1-flash-image",
		"prompt":  "a mountain lake",
		"quality": "hd",
	}
	req, err := MapOpenAIImagesToGeminiGenerateContentRequest(root)
	if err != nil {
		t.Fatalf("map request: %v", err)
	}
	if req.GenerationConfig.ImageConfig == nil || req.GenerationConfig.ImageConfig.ImageSize != "4K" {
		t.Fatalf("gemini-3.1-flash-image hd: imageSize got %v want 4K", req.GenerationConfig.ImageConfig)
	}
}

// 校验语义逐条对齐 Go validateGeminiImageResponseFormat / validateGeminiImageModelOptions。
func TestMapOpenAIImagesToGeminiGenerateContentRequest_Validation(t *testing.T) {
	cases := []struct {
		name    string
		root    apitypes.JSONObject
		wantErr bool
	}{
		{"url_rejected", apitypes.JSONObject{"model": "gemini-3-pro-image", "prompt": "x", "response_format": "url"}, true},
		// 大小写归一化后再比较,挡住 Go 侧会静默放行的 "URL"(客户端要 url 却收到 b64_json)。
		{"url_uppercase_rejected", apitypes.JSONObject{"model": "gemini-3-pro-image", "prompt": "x", "response_format": "URL"}, true},
		{"unknown_format_passes", apitypes.JSONObject{"model": "gemini-3-pro-image", "prompt": "x", "response_format": "webp"}, false},
		{"quality_uppercase_ok", apitypes.JSONObject{"model": "gemini-3-pro-image", "prompt": "x", "quality": "HD"}, false},
		// prompt / n 对齐 Go validateGeminiImagePrompt / validateGeminiImageCount。
		{"prompt_missing", apitypes.JSONObject{"model": "gemini-3-pro-image"}, true},
		{"prompt_blank", apitypes.JSONObject{"model": "gemini-3-pro-image", "prompt": "   "}, true},
		{"n_gt_1_rejected", apitypes.JSONObject{"model": "gemini-3-pro-image", "prompt": "x", "n": float64(4)}, true},
		{"n_1_ok", apitypes.JSONObject{"model": "gemini-3-pro-image", "prompt": "x", "n": float64(1)}, false},
		{"gemini3_bad_size", apitypes.JSONObject{"model": "gemini-3-pro-image", "prompt": "x", "size": "999x999"}, true},
		{"gemini3_bad_quality", apitypes.JSONObject{"model": "gemini-3-pro-image", "prompt": "x", "quality": "ultra"}, true},
		// Pre-2.5 models reject size/quality; 2.5 non-lite accepts them.
		{"below25_size_rejected", apitypes.JSONObject{"model": "gemini-2.0-flash-image", "prompt": "x", "size": "1024x1024"}, true},
		{"below25_quality_rejected", apitypes.JSONObject{"model": "gemini-2.0-flash-image", "prompt": "x", "quality": "hd"}, true},
		{"below25_plain_ok", apitypes.JSONObject{"model": "gemini-2.0-flash-image", "prompt": "x"}, false},
		{"gemini25_size_ok", apitypes.JSONObject{"model": "gemini-2.5-flash-image", "prompt": "x", "size": "1024x1024"}, false},
		{"gemini25_quality_hd_ok", apitypes.JSONObject{"model": "gemini-2.5-flash-image", "prompt": "x", "quality": "hd"}, false},
		{"gemini25_bad_quality", apitypes.JSONObject{"model": "gemini-2.5-flash-image", "prompt": "x", "quality": "ultra"}, true},
		{"gemini25_bad_size", apitypes.JSONObject{"model": "gemini-2.5-flash-image", "prompt": "x", "size": "999x999"}, true},
		{"gemini25_lite_quality_rejected", apitypes.JSONObject{"model": "gemini-2.5-flash-lite-image", "prompt": "x", "quality": "hd"}, true},
		{"gemini25_plain_ok", apitypes.JSONObject{"model": "gemini-2.5-flash-image", "prompt": "x"}, false},
		{"flash_image_size_ok", apitypes.JSONObject{"model": "gemini-3.1-flash-image", "prompt": "x", "size": "1024x1024"}, false},
		{"flash_image_quality_ok", apitypes.JSONObject{"model": "gemini-3.1-flash-image", "prompt": "x", "quality": "hd"}, false},
		{"flash_image_bad_size", apitypes.JSONObject{"model": "gemini-3.1-flash-image", "prompt": "x", "size": "999x999"}, true},
		{"nano_banana_size_ok", apitypes.JSONObject{"model": "gemini-nano-banana-3", "prompt": "x", "size": "1024x1024"}, false},
		{"flash_lite_size_ok", apitypes.JSONObject{"model": "gemini-3.1-flash-lite-image", "prompt": "x", "size": "1024x1024"}, false},
		{"gemini4_size_ok", apitypes.JSONObject{"model": "gemini-4-neon-image", "prompt": "x", "size": "1024x1024"}, false},
		{"gemini4_quality_ok", apitypes.JSONObject{"model": "gemini-4-neon-image", "prompt": "x", "quality": "hd"}, false},
		{"gemini4_bad_size", apitypes.JSONObject{"model": "gemini-4-neon-image", "prompt": "x", "size": "999x999"}, true},
		{"gemini4_bad_quality", apitypes.JSONObject{"model": "gemini-4-neon-image", "prompt": "x", "quality": "ultra"}, true},
		{"gemini4_lite_size_ok", apitypes.JSONObject{"model": "gemini-4-lite-image", "prompt": "x", "size": "1024x1024"}, false},
	}
	for _, tc := range cases {
		if _, err := MapOpenAIImagesToGeminiGenerateContentRequest(tc.root); (err != nil) != tc.wantErr {
			t.Fatalf("%s: err=%v wantErr=%v", tc.name, err, tc.wantErr)
		}
	}
}

func TestMapOpenAIImagesToGeminiGenerateContentRequest_Gemini4(t *testing.T) {
	root := apitypes.JSONObject{
		"model":   "gemini-4-neon-image",
		"prompt":  "a mountain",
		"n":       float64(1),
		"size":    "1792x1024",
		"quality": "hd",
	}
	req, err := MapOpenAIImagesToGeminiGenerateContentRequest(root)
	if err != nil {
		t.Fatalf("map request: %v", err)
	}
	if got := req.GenerationConfig.ResponseModalities; len(got) != 2 || got[0] != "TEXT" || got[1] != "IMAGE" {
		t.Fatalf("responseModalities got %#v want [TEXT IMAGE]", got)
	}
	if req.GenerationConfig.ImageConfig == nil {
		t.Fatalf("imageConfig nil for gemini-4")
	}
	if req.GenerationConfig.ImageConfig.AspectRatio != "16:9" {
		t.Fatalf("aspectRatio got %q want 16:9", req.GenerationConfig.ImageConfig.AspectRatio)
	}
	if req.GenerationConfig.ImageConfig.ImageSize != "4K" {
		t.Fatalf("imageSize got %q want 4K", req.GenerationConfig.ImageConfig.ImageSize)
	}
}

func TestGeminiImageSizeAndAspect(t *testing.T) {
	kindOf := ParseGeminiModelKind
	// 非 hd -> 1K regardless of model
	if got := geminiImageSize(kindOf("gemini-3-pro-image"), "standard"); got != "1K" {
		t.Fatalf("1K case got %q", got)
	}
	// hd + modern non-lite -> 4K (Gemini 3+ all support 4K)
	if got := geminiImageSize(kindOf("gemini-3-pro-image"), "hd"); got != "4K" {
		t.Fatalf("gemini-3-pro-image hd got %q want 4K", got)
	}
	if got := geminiImageSize(kindOf("gemini-3.1-flash-image"), "hd"); got != "4K" {
		t.Fatalf("gemini-3.1-flash-image hd got %q want 4K", got)
	}
	if got := geminiImageSize(kindOf("gemini-nano-banana-3"), "hd"); got != "4K" {
		t.Fatalf("gemini-nano-banana-3 hd got %q want 4K", got)
	}
	if got := geminiImageSize(kindOf("gemini-4-neon-image"), "hd"); got != "4K" {
		t.Fatalf("gemini-4-neon-image hd got %q want 4K", got)
	}
	// hd + non-lite Gemini 2.5 → 2K
	if got := geminiImageSize(kindOf("gemini-2.5-flash-image"), "hd"); got != "2K" {
		t.Fatalf("gemini-2.5-flash-image hd got %q want 2K", got)
	}
	// hd + lite -> 1K (lite models cap at 1K; hd maps to the highest supported size)
	if got := geminiImageSize(kindOf("gemini-4-lite-image"), "hd"); got != "1K" {
		t.Fatalf("gemini-4-lite-image hd got %q want 1K", got)
	}
	if got := geminiImageSize(kindOf("gemini-3.1-flash-lite-image"), "hd"); got != "1K" {
		t.Fatalf("gemini-3.1-flash-lite-image hd got %q want 1K", got)
	}
	if got := geminiImageSize(kindOf("gemini-2.5-flash-lite-image"), "hd"); got != "1K" {
		t.Fatalf("gemini-2.5-flash-lite-image hd got %q want 1K", got)
	}
	// 直接比例透传
	if got := geminiImageAspectRatio("21:9"); got != "21:9" {
		t.Fatalf("aspect passthrough got %q", got)
	}
	// 未知 -> 1:1
	if got := geminiImageAspectRatio("weird"); got != "1:1" {
		t.Fatalf("aspect fallback got %q", got)
	}
	// 空 -> 1:1
	if got := geminiImageAspectRatio(""); got != "1:1" {
		t.Fatalf("aspect empty got %q", got)
	}
}

func TestMapGeminiGenerateContentToOpenAIImagesResponse(t *testing.T) {
	root := apitypes.JSONObject{
		"candidates": []any{
			map[string]any{
				"content": map[string]any{
					// 逐 part 读 text 作为 revised_prompt(与 Go 一致):text 与 inlineData 同 part
					"parts": []any{
						map[string]any{"text": "a red fox running", "inlineData": map[string]any{"mimeType": "image/png", "data": "AAAAbase64"}},
					},
				},
			},
		},
		"usageMetadata": map[string]any{
			"promptTokenCount":     float64(12),
			"candidatesTokenCount": float64(1290),
			"totalTokenCount":      float64(1302),
		},
	}
	out, err := MapGeminiGenerateContentToOpenAIImagesResponseObject(root)
	if err != nil {
		t.Fatalf("map response: %v", err)
	}
	data, _ := out["data"].([]any)
	if len(data) != 1 {
		t.Fatalf("data len got %d want 1 (%#v)", len(data), out["data"])
	}
	item, _ := data[0].(apitypes.JSONObject)
	if item["b64_json"] != "AAAAbase64" {
		t.Fatalf("b64_json got %v", item["b64_json"])
	}
	if item["revised_prompt"] != "a red fox running" {
		t.Fatalf("revised_prompt got %v", item["revised_prompt"])
	}
	usage, _ := out["usage"].(apitypes.JSONObject)
	if usage == nil || usage["input_tokens"] != 12 || usage["output_tokens"] != 1290 || usage["total_tokens"] != 1302 {
		t.Fatalf("usage mapping wrong: %#v", out["usage"])
	}
	if _, ok := out["created"]; !ok {
		t.Fatalf("missing created")
	}
}

// 无图输出必须报错而不是回 200 空 data,否则客户端拿不到失败信号却照样被计费。
// 两种成因分别对齐 Go handler 的 "No candidates returned" / "No image data found in response"。
func TestMapGeminiGenerateContentToOpenAIImagesResponse_NoImage(t *testing.T) {
	cases := []struct {
		name     string
		root     apitypes.JSONObject
		wantCode string
	}{
		{
			name:     "no_candidates",
			root:     apitypes.JSONObject{"promptFeedback": map[string]any{"blockReason": "SAFETY"}},
			wantCode: "upstream_no_candidates",
		},
		{
			name: "candidates_without_inline_data",
			root: apitypes.JSONObject{
				"candidates": []any{
					map[string]any{"finishReason": "IMAGE_SAFETY", "content": map[string]any{"parts": []any{map[string]any{"text": "sorry"}}}},
				},
			},
			wantCode: "upstream_no_image",
		},
	}
	for _, tc := range cases {
		out, err := MapGeminiGenerateContentToOpenAIImagesResponseObject(tc.root)
		if out != nil {
			t.Fatalf("%s: expected no body, got %#v", tc.name, out)
		}
		var uerr *UpstreamResponseError
		if !errors.As(err, &uerr) {
			t.Fatalf("%s: expected *UpstreamResponseError, got %v", tc.name, err)
		}
		if uerr.Code != tc.wantCode {
			t.Fatalf("%s: code got %q want %q", tc.name, uerr.Code, tc.wantCode)
		}
		if uerr.StatusCode != http.StatusInternalServerError {
			t.Fatalf("%s: status got %d want 500", tc.name, uerr.StatusCode)
		}
	}
}

// 计费维度:completion 用 Go 口径(total-prompt,含 thoughts),IMAGE modality 明细
// 必须落到 output_tokens_details.image_tokens —— metrics 在 resp_map 之后提取,
// 没搬过来的字段 usage_fact 就再也读不到。
func TestMapGeminiGenerateContentToOpenAIImagesResponse_UsageDetails(t *testing.T) {
	root := apitypes.JSONObject{
		"candidates": []any{
			map[string]any{"content": map[string]any{"parts": []any{
				map[string]any{"inlineData": map[string]any{"data": "AAAA"}},
			}}},
		},
		"usageMetadata": map[string]any{
			"promptTokenCount":     float64(12),
			"candidatesTokenCount": float64(1290),
			"thoughtsTokenCount":   float64(64),
			"totalTokenCount":      float64(1366),
			"candidatesTokensDetails": []any{
				map[string]any{"modality": "IMAGE", "tokenCount": float64(1290)},
			},
		},
	}
	out, err := MapGeminiGenerateContentToOpenAIImagesResponseObject(root)
	if err != nil {
		t.Fatalf("map response: %v", err)
	}
	usage, _ := out["usage"].(apitypes.JSONObject)
	if usage == nil {
		t.Fatalf("missing usage: %#v", out)
	}
	// Go 口径:1366-12=1354,而不是 candidatesTokenCount 的 1290。
	if usage["output_tokens"] != 1354 {
		t.Fatalf("output_tokens got %v want 1354", usage["output_tokens"])
	}
	details, _ := usage["output_tokens_details"].(apitypes.JSONObject)
	if details == nil || details["image_tokens"] != 1290 {
		t.Fatalf("output_tokens_details got %#v", usage["output_tokens_details"])
	}
	if details["reasoning_tokens"] != 64 {
		t.Fatalf("reasoning_tokens got %v want 64", details["reasoning_tokens"])
	}
}
