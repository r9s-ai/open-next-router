package requesttransform

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/r9s-ai/open-next-router/onr-core/pkg/apitransform"
	"github.com/r9s-ai/open-next-router/onr-core/pkg/apitypes"
	"github.com/r9s-ai/open-next-router/onr-core/pkg/dslconfig"
	"github.com/r9s-ai/open-next-router/onr-core/pkg/dslmeta"
	"github.com/r9s-ai/open-next-router/onr-core/pkg/requestcanon"
	"github.com/r9s-ai/open-next-router/onr-core/pkg/requestvalidate"
)

const (
	contentEncodingIdentity = "identity"
	contentTypeJSON         = "application/json"
)

// ValidationError is returned when the caller's request does not meet the target provider's
// schema requirements (e.g. unsupported response_format type, missing required schema field).
// Relay converts this to a 400 Bad Request so the caller sees a clear validation message
// rather than a generic internal server error.
type ValidationError struct {
	Message string
}

func (e *ValidationError) Error() string { return e.Message }

type ApplyOptions struct {
	ContentEncoding string
	RequestHeaders  http.Header
	// RawQuery is the client's original URL query string captured before routing
	// rewrites; used only by request validation rules with query source.
	RawQuery string
}

type Result struct {
	Body []byte
	// Value is the transformed request object root. It is nil only when callers provide
	// no parsed object root and req_map is not used to rebuild one from raw body.
	Value       map[string]any
	Root        map[string]any
	ContentType string
}

// Apply transforms a request body and parsed request object root using request transform rules.
// meta and t must be non-nil.
// value must already be normalized to a top-level JSON object root. It may be nil when callers
// only have raw body bytes and want req_map to parse the object on demand.
func Apply(meta *dslmeta.Meta, contentType string, body []byte, value map[string]any, t *dslconfig.RequestTransform, opts ApplyOptions) (Result, error) {
	if opts.RequestHeaders != nil {
		meta.RequestHeaders = opts.RequestHeaders
	}
	result := Result{
		Body:        body,
		Value:       value,
		Root:        value,
		ContentType: strings.TrimSpace(contentType),
	}

	out := value
	changed := false
	modelMapped := strings.TrimSpace(meta.DSLModelMapped)
	if out != nil {
		if modelMapped != "" {
			if _, exists := out["model"]; exists {
				if current, ok := out["model"].(string); !ok || current != modelMapped {
					out["model"] = modelMapped
					changed = true
				}
			}
		}
	}

	// Uploads are inlined before validation so req_* rules can assert on them
	// (an images.edits config wants req_required on the image field), and before
	// req_map so the builtin sees them.
	if len(t.InlineFiles) > 0 {
		inlined, err := applyInlineFiles(t.InlineFiles, result.Body, result.ContentType, out)
		if err != nil {
			return Result{}, err
		}
		if inlined != nil {
			out = inlined
			result.Value = out
			result.Root = out
		}
	}

	// Validation runs before any JSON transform so errors reflect the client's
	// original parameters. Not gated on out != nil: header/query rules must run
	// for non-JSON bodies too; body rules with a nil root fail inside Validate.
	if len(t.ValidationRules) > 0 {
		if verr := requestvalidate.Validate(t.ValidationRules, out, meta.RequestHeaders, opts.RawQuery); verr != nil {
			return Result{}, verr
		}
	}

	if out != nil && len(t.JSONOps) > 0 {
		out, err := dslconfig.ApplyJSONOps(meta, out, t.JSONOps)
		if err != nil {
			return Result{}, err
		}
		changed = true
		result.Value = out
		result.Root = out
	}

	reqMapMode := strings.TrimSpace(t.ReqMapMode)
	if reqMapMode == "" {
		if out != nil && len(t.AfterReqMapJSONOps) > 0 {
			out, err := dslconfig.ApplyJSONOps(meta, out, t.AfterReqMapJSONOps)
			if err != nil {
				return Result{}, err
			}
			changed = true
			result.Value = out
			result.Root = out
		}
		if out != nil && (changed || result.Body == nil) {
			reqBody, err := marshalBody(result.Body, out, result.ContentType)
			if err != nil {
				return Result{}, err
			}
			result.Body = reqBody
		}
		return result, nil
	}

	mappedBody, mappedRoot, err := ApplyReqMap(reqMapMode, result.Body, out, opts)
	if err != nil {
		return Result{}, err
	}
	result.Body = mappedBody
	// req_map always emits a JSON object body. When the client sent multipart
	// the declared content type still describes the upload — boundary and all —
	// and forwarding it with a JSON body makes the upstream reject a request
	// that is otherwise correct.
	if requestcanon.IsMultipartFormData(result.ContentType) {
		result.ContentType = contentTypeJSON
	}

	result.Value = mappedRoot
	result.Root = mappedRoot
	if mappedRoot != nil && len(t.AfterReqMapJSONOps) > 0 {
		mappedRoot, err = dslconfig.ApplyJSONOps(meta, mappedRoot, t.AfterReqMapJSONOps)
		if err != nil {
			return Result{}, err
		}
		reqBody, err := marshalBody(result.Body, mappedRoot, result.ContentType)
		if err != nil {
			return Result{}, err
		}
		result.Body = reqBody
		result.Value = mappedRoot
		result.Root = mappedRoot
	}
	return result, nil
}

// ApplyReqMap remaps a request object root to another object-root request schema.
// mode must be a recognized req_map mode string (trimmed internally).
// out should be the already-parsed request object root when available (may be nil); when nil, raw is parsed.
// raw may be nil when out is non-nil.
func ApplyReqMap(mode string, raw []byte, out map[string]any, opts ApplyOptions) ([]byte, map[string]any, error) {
	ce := strings.ToLower(strings.TrimSpace(opts.ContentEncoding))
	if ce != "" && ce != contentEncodingIdentity {
		return nil, nil, fmt.Errorf("cannot transform encoded client request (Content-Encoding=%q)", opts.ContentEncoding)
	}
	if out != nil {
		return applyReqMapObject(mode, apitypes.JSONObject(out))
	}
	root, err := parseReqMapInputObject(mode, raw)
	if err != nil {
		return nil, nil, err
	}
	return applyReqMapObject(mode, root)
}

func applyReqMapObject(mode string, root apitypes.JSONObject) ([]byte, map[string]any, error) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "openai_chat_to_openai_responses":
		var src apitypes.OpenAIChatCompletionsRequest
		if err := src.FromMap(root); err != nil {
			return nil, nil, err
		}
		dst, err := mapOpenAIChatCompletionsToResponsesRequest(&src)
		if err != nil {
			return nil, nil, err
		}
		return marshalReqMapResult(dst)
	case "openai_chat_to_anthropic_messages":
		var src apitypes.OpenAIChatCompletionsRequest
		if err := src.FromMap(root); err != nil {
			return nil, nil, err
		}
		dst, err := mapOpenAIChatCompletionsToClaudeRequest(&src)
		if err != nil {
			return nil, nil, err
		}
		return marshalReqMapResult(dst)
	case "openai_chat_to_gemini_generate_content":
		var src apitypes.OpenAIChatCompletionsRequest
		if err := src.FromMap(root); err != nil {
			return nil, nil, err
		}
		dst := mapOpenAIChatCompletionsToGeminiGenerateContentRequest(&src)
		return marshalReqMapResult(dst)
	case "openai_videos_to_ppio":
		return marshalJSONObjectResult(apitransform.MapOpenAIVideosToPPIORequest, root)
	case "openai_videos_to_seedance":
		return marshalJSONObjectResult(apitransform.MapOpenAIVideosToSeedanceRequest, root)
	case "openai_videos_to_minimax_video":
		return marshalJSONObjectResult(apitransform.MapOpenAIVideosToMinimaxVideoRequest, root)
	case "openai_images_to_qwen_image":
		return marshalJSONObjectResult(apitransform.MapOpenAIImagesToQwenImageRequest, root)
	case "openai_images_to_minimax_image":
		return marshalJSONObjectResult(apitransform.MapOpenAIImagesToMinimaxImageRequest, root)
	case "openai_images_to_gemini_generate_content":
		dst, err := apitransform.MapOpenAIImagesToGeminiGenerateContentRequest(root)
		if err != nil {
			return nil, nil, err
		}
		return marshalReqMapResult(dst)
	case "openai_images_edits_to_gemini_generate_content":
		dst, err := apitransform.MapOpenAIImagesEditsToGeminiGenerateContentRequest(root)
		if err != nil {
			return nil, nil, err
		}
		return marshalReqMapResult(dst)
	case "anthropic_to_openai_chat":
		var src apitypes.ClaudeRequest
		if err := src.FromMap(root); err != nil {
			return nil, nil, err
		}
		dst, err := mapClaudeRequestToOpenAIChatCompletions(&src)
		if err != nil {
			return nil, nil, err
		}
		return marshalReqMapResult(dst)
	case "gemini_to_openai_chat":
		var src apitypes.GeminiGenerateContentRequest
		if err := src.FromMap(root); err != nil {
			return nil, nil, err
		}
		dst, err := mapGeminiGenerateContentRequestToOpenAIChatCompletions(&src)
		if err != nil {
			return nil, nil, err
		}
		return marshalReqMapResult(dst)
	default:
		return nil, nil, fmt.Errorf("unsupported req_map mode %q", mode)
	}
}

func marshalJSONObjectResult(mapFn func(apitypes.JSONObject) (apitypes.JSONObject, error), root apitypes.JSONObject) ([]byte, map[string]any, error) {
	dst, err := mapFn(root)
	if err != nil {
		return nil, nil, err
	}
	body, err := json.Marshal(dst)
	if err != nil {
		return nil, nil, err
	}
	return body, dst, nil
}

func marshalReqMapResult(value apitypes.ToMapper) ([]byte, map[string]any, error) {
	root, err := value.ToMap()
	if err != nil {
		return nil, nil, err
	}
	body, err := json.Marshal(root)
	if err != nil {
		return nil, nil, err
	}
	return body, root, nil
}

const (
	defaultAnthropicMaxTokens = 64 * 1000

	claudeReasoningBudgetLow    = 1024
	claudeReasoningBudgetMedium = 8 * 1024
	claudeReasoningBudgetHigh   = 16 * 1024
	claudeReasoningBudgetXHigh  = 32 * 1024
)

var claudeModelMaxTokensExact = map[string]int{
	"claude-opus-4-6": 128 * 1000,
	"claude-opus-4-1": 32 * 1000,
	"claude-opus-4-0": 32 * 1000,
}

var claudeModelMaxTokensPrefixes = map[string]int{
	"claude-opus":   64 * 1000,
	"claude-sonnet": 64 * 1000,
	"claude-haiku":  64 * 1000,
}

var reasoningEffortBudgetMap = map[string]int{
	reasoningEffortLow:    claudeReasoningBudgetLow,
	reasoningEffortMedium: claudeReasoningBudgetMedium,
	reasoningEffortHigh:   claudeReasoningBudgetHigh,
	reasoningEffortXHigh:  claudeReasoningBudgetXHigh,
}

// mapOpenAIChatCompletionsToResponsesRequest requires a non-nil typed OpenAI chat request.
func mapOpenAIChatCompletionsToResponsesRequest(req *apitypes.OpenAIChatCompletionsRequest) (*apitypes.OpenAIResponsesRequest, error) {
	srcMap, err := req.ToMap()
	if err != nil {
		return nil, err
	}
	mappedObj, err := apitransform.MapOpenAIChatCompletionsToResponsesObject(apitypes.JSONObject(srcMap))
	if err != nil {
		return nil, err
	}
	var dst apitypes.OpenAIResponsesRequest
	if err := dst.FromMap(mappedObj); err != nil {
		return nil, err
	}
	return &dst, nil
}

// mapOpenAIChatCompletionsToClaudeRequest requires a non-nil typed OpenAI chat request.
func mapOpenAIChatCompletionsToClaudeRequest(req *apitypes.OpenAIChatCompletionsRequest) (*apitypes.ClaudeRequest, error) {
	tools, toolChoice := buildClaudeToolsAndChoice(req)
	dst := &apitypes.ClaudeRequest{
		Model:       req.Model,
		Temperature: req.Temperature,
		TopP:        req.TopP,
		Tools:       tools,
		ToolChoice:  toolChoice,
		ServiceTier: req.ServiceTier,
	}
	if req.Stream {
		stream := true
		dst.Stream = &stream
	}
	if req.User != "" {
		dst.Metadata = &apitypes.ClaudeMetadata{UserId: req.User}
	}
	if req.FallbackCreditToken != "" {
		dst.FallbackCreditToken = req.FallbackCreditToken
	}
	if len(req.Fallbacks) > 0 {
		// Fallback shares the same struct type as ClaudeRequest.Fallbacks, so the
		// slice is forwarded directly. Per-fallback adjustments below mirror what is
		// done for the primary model in this function:
		//   - MaxTokens: capped against the fallback model's limit (primary model cap is at line 291).
		//   - Thinking: adaptive is downgraded if the fallback model does not support it
		//     (primary model thinking is derived from ReasoningEffort at line 285).
		//   - Model: forwarded as-is; relay's channel filter replaces the slug with the
		//     configured upstream slug before the request reaches the upstream, so alias
		//     normalization (e.g. claude-2 → claude-2.1) is not applied here.
		dst.Fallbacks = req.Fallbacks
		for _, fb := range dst.Fallbacks {
			if fb == nil || fb.Model == "" {
				// nil and empty-model elements are rejected by decodeFallbackListFromMapField;
				// skip defensively in case the caller constructs the slice directly.
				continue
			}
			modelMax := claudeModelMaxTokens(fb.Model)
			if fb.MaxTokens != nil && *fb.MaxTokens > modelMax {
				fb.MaxTokens = &modelMax
			}
			fb.Thinking = normalizeFallbackThinking(fb.Thinking, fb.Model)
		}
	}
	if stopSequences := normalizeStopSequences(req.Stop); len(stopSequences) > 0 {
		dst.StopSequences = stopSequences
	}
	if req.ReasoningEffort != "" {
		dst.Thinking = convertReasoningEffortToThinking(req.ReasoningEffort, dst.Model)
	}

	maxTokens := req.MaxTokens
	if req.MaxCompletionTokens > maxTokens {
		maxTokens = req.MaxCompletionTokens
	}
	modelMaxTokens := claudeModelMaxTokens(dst.Model)
	if maxTokens <= 0 || maxTokens > modelMaxTokens {
		maxTokens = modelMaxTokens
	}
	dst.MaxTokens = &maxTokens

	switch dst.Model {
	case "claude-instant-1":
		dst.Model = "claude-instant-1.1"
	case "claude-2":
		dst.Model = "claude-2.1"
	}

	system, messages, err := convertOpenAIChatMessages(req.Messages)
	if err != nil {
		return nil, err
	}
	if len(system) > 0 {
		dst.System = system
	}
	dst.Messages = messages

	if req.ResponseFormat != nil {
		outputConfig, err := convertResponseFormatToClaudeOutputConfig(req.ResponseFormat)
		if err != nil {
			return nil, err
		}
		if outputConfig != nil {
			dst.OutputConfig = outputConfig
		}
	}
	return dst, nil
}

// convertResponseFormatToClaudeOutputConfig converts OpenAI response_format to Claude output_config.
// "text" or absent → nil, nil (no output_config needed)
// "json_object" → error (Claude requires an explicit schema; schemaless JSON object mode is not supported)
// "json_schema" → output_config.format.type = "json_schema" + schema from json_schema.schema
// "json_schema" without schema, or schema missing additionalProperties:false → error
// strict: true on json_schema means the caller's schema already encodes all constraints — no extra mapping needed.
// rf must be non-nil.
func convertResponseFormatToClaudeOutputConfig(rf *apitypes.OpenAIChatResponseFormat) (*apitypes.ClaudeOutputConfig, error) {
	switch rf.Type {
	case "json_object":
		return nil, &ValidationError{Message: "response_format type json_object is not supported for Claude: use json_schema with an explicit schema instead"}
	case "json_schema":
		if rf.JSONSchema == nil || rf.JSONSchema.Schema == nil {
			return nil, &ValidationError{Message: "response_format type json_schema requires a non-empty json_schema.schema"}
		}
		schema := rf.JSONSchema.Schema
		if ap, ok := schema["additionalProperties"].(bool); !ok || ap {
			return nil, &ValidationError{Message: "response_format json_schema.schema must set additionalProperties to false (Claude requires strict schema validation)"}
		}
		return &apitypes.ClaudeOutputConfig{
			Format: &apitypes.ClaudeJsonOutputFormat{
				Type:   "json_schema",
				Schema: schema,
			},
		}, nil
	default:
		return nil, nil
	}
}

// buildClaudeToolsAndChoice requires a non-nil typed OpenAI chat request.
func buildClaudeToolsAndChoice(req *apitypes.OpenAIChatCompletionsRequest) ([]apitypes.ClaudeTool, *apitypes.ClaudeToolChoice) {
	tools := make([]apitypes.ClaudeTool, 0, len(req.Tools))
	for i := range req.Tools {
		tool := req.Tools[i]
		toolType := tool.Type
		if toolType == "" {
			toolType = "function"
		}
		if toolType == "web_search" {
			tools = append(tools, apitypes.ClaudeTool{
				Type: "web_search_20260209",
				Name: "web_search",
			})
			continue
		}
		if toolType != "function" || tool.Function == nil {
			continue
		}

		properties := map[string]any{}
		if rawProperties, ok := tool.Function.Parameters["properties"].(map[string]any); ok {
			properties = rawProperties
		}
		required := collectRequiredProperties(tool.Function.Parameters["required"])
		schemaType := "object"
		if rawType, ok := tool.Function.Parameters["type"].(string); ok && strings.TrimSpace(rawType) != "" {
			schemaType = rawType
		}
		tools = append(tools, apitypes.ClaudeTool{
			Name:        tool.Function.Name,
			Description: tool.Function.Description,
			InputSchema: &apitypes.ClaudeInputSchema{
				Type:       schemaType,
				Properties: properties,
				Required:   required,
			},
		})
	}
	if len(tools) == 0 {
		return tools, nil
	}

	choice := &apitypes.ClaudeToolChoice{Type: "auto"}
	if req.ToolChoice == nil {
		return tools, choice
	}
	switch {
	case req.ToolChoice.Function != nil:
		choice.Type = "tool"
		choice.Name = req.ToolChoice.Function.Function.Name
	case req.ToolChoice.Mode != "":
		choice.Type = req.ToolChoice.Mode
		if choice.Type == "required" {
			choice.Type = "any"
		}
	}
	return tools, choice
}

// collectRequiredProperties extracts a list of required property names from a JSON schema
// "required" field value. v may be []string or []any (mixed arrays have non-string items skipped).
// Returns nil for any other type.
func collectRequiredProperties(v any) []string {
	switch typed := v.(type) {
	case []string:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			if s := strings.TrimSpace(item); s != "" {
				out = append(out, s)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(typed))
		for _, item := range typed {
			s, ok := item.(string)
			if !ok {
				continue
			}
			if trimmed := strings.TrimSpace(s); trimmed != "" {
				out = append(out, trimmed)
			}
		}
		return out
	default:
		return nil
	}
}

func convertOpenAIChatMessages(messages []apitypes.OpenAIChatMessage) ([]apitypes.ClaudeTextContent, []apitypes.ClaudeMessage, error) {
	system := make([]apitypes.ClaudeTextContent, 0)
	out := make([]apitypes.ClaudeMessage, 0, len(messages))

	for i := range messages {
		msg := messages[i]
		switch msg.Role {
		case "system", "developer":
			system = append(system, extractSystemBlocks(msg)...)
		case "tool":
			content := buildClaudeToolResults(msg)
			if len(content) == 0 {
				continue
			}
			out = append(out, apitypes.ClaudeMessage{
				Role:    "user",
				Content: content,
			})
		case "function":
			content := buildClaudeTextBlocks(msg.Content)
			if len(content) == 0 {
				continue
			}
			out = append(out, apitypes.ClaudeMessage{
				Role:    "user",
				Content: content,
			})
		default:
			content, err := buildClaudeMessageContent(msg)
			if err != nil {
				return nil, nil, err
			}
			if len(content) == 0 {
				continue
			}
			out = append(out, apitypes.ClaudeMessage{
				Role:    msg.Role,
				Content: content,
			})
		}
	}

	return system, out, nil
}

func extractSystemBlocks(msg apitypes.OpenAIChatMessage) []apitypes.ClaudeTextContent {
	texts := buildClaudeTextBlocks(msg.Content)
	out := make([]apitypes.ClaudeTextContent, 0, len(texts))
	for _, block := range texts {
		textBlock, ok := block.(*apitypes.ClaudeTextContent)
		if !ok {
			continue
		}
		out = append(out, *textBlock)
	}
	return out
}

func buildClaudeMessageContent(msg apitypes.OpenAIChatMessage) ([]apitypes.ClaudeContent, error) {
	content := make([]apitypes.ClaudeContent, 0, len(msg.ToolCalls)+4)
	for i := range msg.ToolCalls {
		toolCall := msg.ToolCalls[i]
		if toolCall.Function == nil || toolCall.ID == "" || toolCall.Function.Name == "" {
			continue
		}
		input := map[string]any{}
		if strings.TrimSpace(toolCall.Function.Arguments) != "" {
			if err := json.Unmarshal([]byte(toolCall.Function.Arguments), &input); err != nil {
				return nil, err
			}
		}
		content = append(content, &apitypes.ClaudeToolUseContent{
			ClaudeBaseContent: apitypes.ClaudeBaseContent{Type: "tool_use"},
			Id:                toolCall.ID,
			Name:              toolCall.Function.Name,
			Input:             input,
		})
	}
	content = append(content, buildClaudeBlocks(msg.Content)...)
	return content, nil
}

func buildClaudeToolResults(msg apitypes.OpenAIChatMessage) []apitypes.ClaudeContent {
	blocks := buildClaudeTextBlocks(msg.Content)
	if len(blocks) == 0 {
		return nil
	}
	content := make([]apitypes.ClaudeContent, 0, len(blocks))
	for _, block := range blocks {
		textBlock, ok := block.(*apitypes.ClaudeTextContent)
		if !ok || textBlock.Text == "" {
			continue
		}
		content = append(content, &apitypes.ClaudeToolResultContent{
			ClaudeBaseContent: apitypes.ClaudeBaseContent{Type: "tool_result"},
			ToolUseId:         msg.ToolCallID,
			Content:           textBlock.Text,
		})
	}
	return content
}

func buildClaudeTextBlocks(content *apitypes.OpenAIChatMessageContent) []apitypes.ClaudeContent {
	all := buildClaudeBlocks(content)
	out := make([]apitypes.ClaudeContent, 0, len(all))
	for _, block := range all {
		if textBlock, ok := block.(*apitypes.ClaudeTextContent); ok && textBlock.Text != "" {
			out = append(out, textBlock)
		}
	}
	return out
}

func buildClaudeBlocks(content *apitypes.OpenAIChatMessageContent) []apitypes.ClaudeContent {
	if content == nil {
		return nil
	}
	if content.Text != nil {
		if text := strings.TrimSpace(*content.Text); text != "" {
			return []apitypes.ClaudeContent{
				&apitypes.ClaudeTextContent{
					ClaudeBaseContent: apitypes.ClaudeBaseContent{Type: "text"},
					Text:              *content.Text,
				},
			}
		}
		return nil
	}

	out := make([]apitypes.ClaudeContent, 0, len(content.Parts))
	for i := range content.Parts {
		part := content.Parts[i]
		switch part.Type {
		case "", "text":
			if strings.TrimSpace(part.Text) == "" {
				continue
			}
			out = append(out, &apitypes.ClaudeTextContent{
				ClaudeBaseContent: apitypes.ClaudeBaseContent{Type: "text"},
				Text:              part.Text,
			})
		case "image_url":
			if part.ImageURL == nil || strings.TrimSpace(part.ImageURL.URL) == "" {
				continue
			}
			if inlineData, ok := dataURLToInlineData(part.ImageURL.URL); ok {
				out = append(out, &apitypes.ClaudeImageContent{
					ClaudeBaseContent: apitypes.ClaudeBaseContent{Type: "image"},
					Source: &apitypes.ClaudeBase64Source{
						ClaudeBaseSource: apitypes.ClaudeBaseSource{Type: "base64"},
						MediaType:        inlineData.MimeType,
						Data:             inlineData.Data,
					},
				})
				continue
			}
			out = append(out, &apitypes.ClaudeImageContent{
				ClaudeBaseContent: apitypes.ClaudeBaseContent{Type: "image"},
				Source: &apitypes.ClaudeURLSource{
					ClaudeBaseSource: apitypes.ClaudeBaseSource{Type: "url"},
					URL:              part.ImageURL.URL,
				},
			})
		default:
			if strings.TrimSpace(part.Text) == "" {
				continue
			}
			out = append(out, &apitypes.ClaudeTextContent{
				ClaudeBaseContent: apitypes.ClaudeBaseContent{Type: "text"},
				Text:              part.Text,
			})
		}
	}
	return out
}

// normalizeStopSequences converts an OpenAI stop field to a list of non-empty stop strings.
// stop may be nil (returns nil). Empty strings within the list are skipped.
func normalizeStopSequences(stop *apitypes.OpenAIChatStop) []string {
	if stop == nil {
		return nil
	}
	if strings.TrimSpace(stop.String) != "" {
		return []string{stop.String}
	}
	out := make([]string, 0, len(stop.List))
	for _, item := range stop.List {
		if s := strings.TrimSpace(item); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// convertReasoningEffortToThinking maps an OpenAI reasoning_effort string to a Claude ThinkingConfig.
// reasoning is lowercased and trimmed internally; model is trimmed to determine adaptive-thinking support.
// Empty/none/off/disabled/minimal reasoning maps to a disabled config.
func convertReasoningEffortToThinking(reasoning string, model string) *apitypes.ThinkingConfig {
	normalized := strings.ToLower(strings.TrimSpace(reasoning))
	switch normalized {
	case "", "none", "minimal", "off", "disabled":
		return &apitypes.ThinkingConfig{
			Data: &apitypes.ThinkingConfigDisabled{
				BaseThinkingConfig: apitypes.BaseThinkingConfig{Type: "disabled"},
			},
		}
	}
	if supportsAdaptiveThinking(model) {
		return &apitypes.ThinkingConfig{
			Data: &apitypes.ThinkingConfigAdaptive{
				BaseThinkingConfig: apitypes.BaseThinkingConfig{Type: "adaptive"},
				Display:            "omitted",
			},
		}
	}
	if budget, ok := reasoningEffortBudgetMap[normalized]; ok {
		return &apitypes.ThinkingConfig{
			Data: &apitypes.ThinkingConfigEnabled{
				BaseThinkingConfig: apitypes.BaseThinkingConfig{Type: "enabled"},
				BudgetTokens:       budget,
				Display:            "omitted",
			},
		}
	}
	return &apitypes.ThinkingConfig{
		Data: &apitypes.ThinkingConfigDisabled{
			BaseThinkingConfig: apitypes.BaseThinkingConfig{Type: "disabled"},
		},
	}
}

// supportsAdaptiveThinking reports whether model supports the "adaptive" Claude thinking mode.
// model is lowercased and trimmed internally; raw value is accepted.
func supportsAdaptiveThinking(model string) bool {
	normalized := strings.ToLower(strings.TrimSpace(model))
	return strings.HasPrefix(normalized, "claude-opus-4-6") || strings.HasPrefix(normalized, "claude-sonnet-4-6")
}

// normalizeFallbackThinking returns a thinking config appropriate for model.
// Adaptive thinking is downgraded to enabled with high budget for models that don't support it.
func normalizeFallbackThinking(thinking *apitypes.ThinkingConfig, model string) *apitypes.ThinkingConfig {
	if thinking == nil || thinking.Data == nil {
		return thinking
	}
	if _, ok := thinking.Data.(*apitypes.ThinkingConfigAdaptive); !ok {
		return thinking
	}
	if supportsAdaptiveThinking(model) {
		return thinking
	}
	return &apitypes.ThinkingConfig{
		Data: &apitypes.ThinkingConfigEnabled{
			BaseThinkingConfig: apitypes.BaseThinkingConfig{Type: "enabled"},
			BudgetTokens:       claudeReasoningBudgetHigh,
			Display:            "omitted",
		},
	}
}

// claudeModelMaxTokens returns the max_tokens ceiling for the given Claude model.
// model is lowercased and trimmed internally; raw value is accepted.
// Falls back to defaultAnthropicMaxTokens for unrecognized models.
func claudeModelMaxTokens(model string) int {
	normalized := strings.ToLower(strings.TrimSpace(model))
	if normalized == "" {
		return defaultAnthropicMaxTokens
	}
	if limit, ok := claudeModelMaxTokensExact[normalized]; ok {
		return limit
	}
	for prefix, limit := range claudeModelMaxTokensPrefixes {
		if strings.HasPrefix(normalized, prefix) {
			return limit
		}
	}
	return defaultAnthropicMaxTokens
}

const (
	reasoningEffortLow      = "low"
	reasoningEffortMedium   = "medium"
	reasoningEffortHigh     = "high"
	reasoningEffortXHigh    = "xhigh"
	reasoningEffortNone     = "none"
	reasoningEffortOff      = "off"
	reasoningEffortDisabled = "disabled"
	roleAssistant           = "assistant"
	roleUser                = "user"
)

var mimeTypeMap = map[string]string{
	"json_object": "application/json",
	"text":        "text/plain",
}

var openAIToGeminiModalities = map[string]string{
	"text":  "TEXT",
	"image": "IMAGE",
	"audio": "AUDIO",
	"video": "VIDEO",
}

// mapOpenAIChatCompletionsToGeminiGenerateContentRequest maps a parsed Chat request
// to GenerateContent. A nil req produces an empty request; model is the upstream ID.
// Handles: system → SystemInstruction, assistant tool_calls → functionCall parts,
// role=tool → functionResponse parts, tool_choice → ToolConfig, stop → StopSequences.
func mapOpenAIChatCompletionsToGeminiGenerateContentRequest(req *apitypes.OpenAIChatCompletionsRequest) *apitypes.GeminiGenerateContentRequest {
	if req == nil {
		return &apitypes.GeminiGenerateContentRequest{}
	}

	maxOutputTokens := req.MaxTokens
	if req.MaxCompletionTokens > 0 {
		maxOutputTokens = req.MaxCompletionTokens
	}
	usesModernFields := apitransform.ParseGeminiModelKind(req.Model).IsModern()
	dst := &apitypes.GeminiGenerateContentRequest{
		Contents: make([]apitypes.ChatContent, 0, len(req.Messages)),
		GenerationConfig: apitypes.ChatGenerationConfig{
			Temperature:     req.Temperature,
			TopP:            req.TopP,
			MaxOutputTokens: maxOutputTokens,
		},
	}
	if req.ResponseFormat != nil {
		if mimeType, ok := mimeTypeMap[req.ResponseFormat.Type]; ok {
			dst.GenerationConfig.ResponseMimeType = mimeType
		}
		if req.ResponseFormat.JSONSchema != nil {
			// Schema is forwarded verbatim. OpenAI JSON Schema allows fields that
			// Gemini's responseSchema (OpenAPI 3.0 subset) does not: $schema, $defs,
			// additionalProperties, etc. Scrubbing these is not attempted here because
			// schema structure is arbitrary and silent removal can produce incorrect
			// schemas. If the schema is incompatible, Gemini will return a 400 that
			// correctly surfaces the issue. Use DSL json_ops to strip unsupported
			// fields before they reach this route.
			dst.GenerationConfig.ResponseSchema = req.ResponseFormat.JSONSchema.Schema
			dst.GenerationConfig.ResponseMimeType = mimeTypeMap["json_object"]
		}
	}
	if len(req.Tools) > 0 {
		if functions := convertOpenAIChatToolsToGeminiFunctions(req.Tools); len(functions) > 0 {
			dst.Tools = []apitypes.ChatTools{{FunctionDeclarations: functions}}
		}
	} else if len(req.Functions) > 0 {
		dst.Tools = []apitypes.ChatTools{{FunctionDeclarations: req.Functions}}
	}
	if usesModernFields {
		if modalities := convertModalitiesToGemini(req.Modalities); len(modalities) > 0 {
			dst.GenerationConfig.ResponseModalities = modalities
		}
	}
	if stopSequences := normalizeStopSequences(req.Stop); len(stopSequences) > 0 {
		dst.GenerationConfig.StopSequences = stopSequences
	}
	if req.ToolChoice != nil {
		dst.ToolConfig = convertOpenAIToolChoiceToGeminiToolConfig(req.ToolChoice)
	}
	// top_k is not mapped: OpenAI Chat Completions has no top_k parameter.
	// Clients that need top_k should use the native Gemini API or inject it
	// via DSL generation_config overrides.
	//
	// parallel_tool_calls is not mapped: Gemini has no equivalent control.
	// Gemini always allows multiple functionCall parts in a single response.
	// See docs/references/known-issues/openai-chat-to-gemini-mapping-gaps.md.

	// Pre-pass: build toolCallID → functionName for role=tool message lookups.
	toolCallIDToName := buildGeminiToolCallIDMap(req.Messages)

	var systemParts []apitypes.Part
	for i := range req.Messages {
		msg := req.Messages[i]
		switch msg.Role {
		case "system", "developer":
			systemParts = append(systemParts, buildGeminiPartsFromMessageContent(msg.Content, usesModernFields)...)
		case roleAssistant:
			parts := buildGeminiPartsFromMessageContent(msg.Content, usesModernFields)
			for _, tc := range msg.ToolCalls {
				if tc.Function == nil {
					continue
				}
				args := map[string]any{}
				if rawArgs := strings.TrimSpace(tc.Function.Arguments); rawArgs != "" {
					var v any
					if err := json.Unmarshal([]byte(rawArgs), &v); err == nil {
						if m, ok := v.(map[string]any); ok && m != nil {
							args = m
						}
					}
				}
				callID, thoughtSignature := decodeGeminiToolCallID(tc.ID)
				parts = append(parts, apitypes.Part{
					FunctionCall: &apitypes.FunctionCall{
						FunctionName: tc.Function.Name,
						Arguments:    args,
						ID:           callID,
					},
					ThoughtSignature: thoughtSignature,
				})
			}
			if len(parts) > 0 {
				dst.Contents = append(dst.Contents, apitypes.ChatContent{Role: "model", Parts: parts})
			}
		case "tool":
			name := toolCallIDToName[msg.ToolCallID]
			if name == "" {
				name = msg.Name
			}
			// Decode the encoded tool_call_id back to the original Gemini functionCall
			// id (and discard the thoughtSignature, which belongs to the call side).
			callID, _ := decodeGeminiToolCallID(msg.ToolCallID)
			part := apitypes.Part{
				FunctionResponse: &apitypes.FunctionResponse{
					Name:     name,
					Response: geminiToolResponseFromContent(msg.Content),
					ID:       callID,
				},
			}
			// Parallel tool results must arrive as parts of a single user turn.
			// Merge into the previous turn when it already holds only functionResponse parts.
			if n := len(dst.Contents); n > 0 && isAllFunctionResponseTurn(dst.Contents[n-1]) {
				dst.Contents[n-1].Parts = append(dst.Contents[n-1].Parts, part)
			} else {
				dst.Contents = append(dst.Contents, apitypes.ChatContent{
					Role:  roleUser,
					Parts: []apitypes.Part{part},
				})
			}
		default:
			parts := buildGeminiPartsFromMessageContent(msg.Content, usesModernFields)
			if len(parts) > 0 {
				dst.Contents = append(dst.Contents, apitypes.ChatContent{Role: roleUser, Parts: parts})
			}
		}
	}

	if len(systemParts) > 0 {
		dst.SystemInstruction = &apitypes.ChatContent{Parts: systemParts}
	}

	if strings.TrimSpace(req.ReasoningEffort) != "" {
		dst.GenerationConfig.ThinkingConfig = convertReasoningEffortToGeminiThinkingConfig(req.ReasoningEffort, req.Model)
	}

	return dst
}

// decodeGeminiToolCallID splits a tool call id that may have been encoded by the
// response transform (apitransform.encodeGeminiToolCallID) back into the original
// functionCall id and the thoughtSignature (which is empty for older responses that
// predate this encoding). '|' is the separator; it is not a valid base64 character
// so it cannot appear in a thoughtSignature value.
func decodeGeminiToolCallID(encoded string) (id, thoughtSignature string) {
	if idx := strings.IndexByte(encoded, '|'); idx >= 0 {
		return encoded[:idx], encoded[idx+1:]
	}
	return encoded, ""
}

// buildGeminiToolCallIDMap builds a toolCallID → functionName lookup from all
// assistant messages' tool_calls for use when mapping role=tool messages.
func buildGeminiToolCallIDMap(messages []apitypes.OpenAIChatMessage) map[string]string {
	out := make(map[string]string)
	for _, msg := range messages {
		for _, tc := range msg.ToolCalls {
			if tc.ID != "" && tc.Function != nil && tc.Function.Name != "" {
				out[tc.ID] = tc.Function.Name
			}
		}
	}
	return out
}

// convertOpenAIToolChoiceToGeminiToolConfig maps an OpenAI tool_choice value to a Gemini
// ToolConfig. Returns nil when the choice has no Gemini equivalent.
func convertOpenAIToolChoiceToGeminiToolConfig(choice *apitypes.OpenAIChatToolChoice) *apitypes.ToolConfig {
	if choice == nil {
		return nil
	}
	var cfg apitypes.FunctionCallingConfig
	if choice.Function != nil {
		cfg.Mode = "ANY"
		if name := strings.TrimSpace(choice.Function.Function.Name); name != "" {
			cfg.AllowedFunctionNames = []string{name}
		}
	} else {
		geminiMode, ok := openAIToolChoiceModeToGemini[strings.ToLower(strings.TrimSpace(choice.Mode))]
		if !ok {
			return nil
		}
		cfg.Mode = geminiMode
	}
	return &apitypes.ToolConfig{FunctionCallingConfig: &cfg}
}

// isAllFunctionResponseTurn reports whether c is a user turn where every part has a
// non-nil FunctionResponse (Gemini Part is a discriminated union, so a part with
// FunctionResponse set is a function-response part). Used to decide whether a new
// tool result should be merged into the existing turn rather than starting a new one
// (parallel tool calls).
func isAllFunctionResponseTurn(c apitypes.ChatContent) bool {
	if c.Role != roleUser || len(c.Parts) == 0 {
		return false
	}
	for _, p := range c.Parts {
		if p.FunctionResponse == nil {
			return false
		}
	}
	return true
}

// geminiToolResponseFromContent extracts a tool result for a Gemini functionResponse part.
// JSON object content is decoded directly; plain text is wrapped as {"output": text}.
func geminiToolResponseFromContent(content *apitypes.OpenAIChatMessageContent) any {
	if content == nil {
		return map[string]any{}
	}
	var text string
	if content.Text != nil {
		text = *content.Text
	} else {
		var sb strings.Builder
		for _, p := range content.Parts {
			_, _ = sb.WriteString(p.Text)
		}
		text = sb.String()
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return map[string]any{}
	}
	var v any
	if err := json.Unmarshal([]byte(text), &v); err == nil {
		if m, ok := v.(map[string]any); ok {
			return m
		}
	}
	return map[string]any{"output": text}
}

func convertOpenAIChatToolsToGeminiFunctions(tools []apitypes.OpenAIChatTool) []apitypes.OpenAIFunctionDefinition {
	if len(tools) == 0 {
		return nil
	}
	functions := make([]apitypes.OpenAIFunctionDefinition, 0, len(tools))
	for i := range tools {
		tool := tools[i]
		if strings.TrimSpace(tool.Type) != "function" || tool.Function == nil {
			continue
		}
		functions = append(functions, *tool.Function)
	}
	return functions
}

// buildGeminiPartsFromMessageContent converts text and inline images. content may
// be nil; usesModernFields controls per-part media resolution for Gemini 3+.
func buildGeminiPartsFromMessageContent(content *apitypes.OpenAIChatMessageContent, usesModernFields bool) []apitypes.Part {
	if content == nil {
		return nil
	}
	if content.Text != nil {
		if strings.TrimSpace(*content.Text) == "" {
			return nil
		}
		return []apitypes.Part{{Text: *content.Text}}
	}

	parts := make([]apitypes.Part, 0, len(content.Parts))
	for i := range content.Parts {
		part := content.Parts[i]
		switch part.Type {
		case "", "text", "input_text":
			if strings.TrimSpace(part.Text) == "" {
				continue
			}
			parts = append(parts, apitypes.Part{Text: part.Text})
		case "image_url":
			if part.ImageURL == nil || strings.TrimSpace(part.ImageURL.URL) == "" {
				continue
			}
			inlineData, ok := dataURLToInlineData(part.ImageURL.URL)
			if !ok {
				continue
			}
			geminiPart := apitypes.Part{InlineData: inlineData}
			if usesModernFields {
				geminiPart.MediaResolution = convertDetailToMediaResolution(part.ImageURL.Detail)
			}
			parts = append(parts, geminiPart)
		case "input_audio":
			if part.InputAudio == nil || strings.TrimSpace(part.InputAudio.Data) == "" {
				continue
			}
			mimeType := "audio/wav"
			if f := strings.ToLower(strings.TrimSpace(part.InputAudio.Format)); f != "" {
				mimeType = "audio/" + f
			}
			parts = append(parts, apitypes.Part{InlineData: &apitypes.InlineData{
				MimeType: mimeType,
				Data:     part.InputAudio.Data,
			}})
		case "file":
			// file_id references OpenAI's Files API which is a separate system from
			// Gemini's Files API; file IDs cannot be cross-referenced, so skip.
			// See docs/references/known-issues/openai-chat-to-gemini-mapping-gaps.md.
			if part.File == nil || part.File.FileID != "" {
				continue
			}
			rawData := strings.TrimSpace(part.File.FileData)
			if rawData == "" {
				continue
			}
			var inlineData *apitypes.InlineData
			if strings.HasPrefix(rawData, "data:") {
				// Data URL: reuse existing parser to extract MIME type and base64 data.
				inlineData, _ = dataURLToInlineData(rawData)
			} else {
				// Raw base64: derive MIME type from filename extension.
				if mimeType := mimeTypeFromFilename(part.File.Filename); mimeType != "" {
					inlineData = &apitypes.InlineData{MimeType: mimeType, Data: rawData}
				}
			}
			if inlineData != nil {
				parts = append(parts, apitypes.Part{InlineData: inlineData})
			}
		}
	}
	return parts
}

func dataURLToInlineData(value string) (*apitypes.InlineData, bool) {
	if !strings.HasPrefix(value, "data:") {
		return nil, false
	}
	comma := strings.IndexByte(value, ',')
	if comma <= len("data:") {
		return nil, false
	}
	header := value[len("data:"):comma]
	data := value[comma+1:]
	mimeType := header
	if semi := strings.IndexByte(header, ';'); semi >= 0 {
		mimeType = header[:semi]
	}
	mimeType = strings.TrimSpace(mimeType)
	if mimeType == "" || data == "" {
		return nil, false
	}
	return &apitypes.InlineData{
		MimeType: mimeType,
		Data:     data,
	}, true
}

// fileExtMimeTypes maps lowercase file extensions (including the leading dot) to
// MIME types accepted by Gemini inlineData (documents, images, audio, video).
var fileExtMimeTypes = map[string]string{
	".pdf":  "application/pdf",
	".txt":  "text/plain",
	".html": "text/html",
	".htm":  "text/html",
	".css":  "text/css",
	".js":   "text/javascript",
	".ts":   "text/x-typescript",
	".csv":  "text/csv",
	".md":   "text/markdown",
	".py":   "text/x-python",
	".json": "application/json",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".png":  "image/png",
	".gif":  "image/gif",
	".webp": "image/webp",
	".heic": "image/heic",
	".heif": "image/heif",
	".wav":  "audio/wav",
	".mp3":  "audio/mpeg",
	".aiff": "audio/aiff",
	".aif":  "audio/aiff",
	".aac":  "audio/aac",
	".ogg":  "audio/ogg",
	".flac": "audio/flac",
	".mp4":  "video/mp4",
	".mpeg": "video/mpeg",
	".mpg":  "video/mpeg",
	".mov":  "video/quicktime",
	".avi":  "video/avi",
	".flv":  "video/x-flv",
	".webm": "video/webm",
	".wmv":  "video/wmv",
	".3gpp": "video/3gpp",
	".3gp":  "video/3gpp",
}

// allowedReqMapModes is the set of recognised req_map mode values.
var allowedReqMapModes = map[string]struct{}{
	"openai_chat_to_openai_responses":                {},
	"openai_chat_to_anthropic_messages":              {},
	"openai_chat_to_gemini_generate_content":         {},
	"openai_images_to_gemini_generate_content":       {},
	"openai_images_to_minimax_image":                 {},
	"openai_images_to_qwen_image":                    {},
	"openai_images_edits_to_gemini_generate_content": {},
	"openai_videos_to_ppio":                          {},
	"openai_videos_to_seedance":                      {},
	"openai_videos_to_minimax_video":                 {},
	"anthropic_to_openai_chat":                       {},
	"gemini_to_openai_chat":                          {},
}

// mimeTypeFromFilename returns the MIME type for file extensions that Gemini
// inlineData accepts (documents, images, audio, video). Returns "" for
// unrecognised extensions so the caller can skip the part.
// mimeTypeFromFilename returns the MIME type for the file extension of filename.
// filename may be empty or lack an extension (returns ""). The extension lookup is case-insensitive.
func mimeTypeFromFilename(filename string) string {
	dot := strings.LastIndex(filename, ".")
	if dot < 0 {
		return ""
	}
	return fileExtMimeTypes[strings.ToLower(filename[dot:])]
}

// convertReasoningEffortToGeminiThinkingConfig maps a non-empty OpenAI reasoning_effort string to
// a Gemini thinking config appropriate for model. Unknown model IDs use effort-based levels.
// reasoningEffort must be non-empty (callers gate on this); model is used for version detection.
func convertReasoningEffortToGeminiThinkingConfig(reasoningEffort string, model string) *apitypes.GeminiThinkingConfig {
	kind := apitransform.ParseGeminiModelKind(model)
	if kind.IsModern() {
		thinkingLevel := "MEDIUM"
		switch reasoningEffort {
		case reasoningEffortLow:
			thinkingLevel = "LOW"
		case reasoningEffortMedium:
			thinkingLevel = "MEDIUM"
		case reasoningEffortHigh:
			thinkingLevel = "HIGH"
		case reasoningEffortNone, reasoningEffortDisabled, reasoningEffortOff:
			// Gemini 3+ cannot disable thinking; low is the closest supported level.
			thinkingLevel = "LOW"
		case reasoningEffortXHigh:
			thinkingLevel = "HIGH"
			lowerModel := strings.ToLower(model)
			if kind.Major() >= 4 && (strings.Contains(lowerModel, "-neon") || strings.Contains(lowerModel, "-hydrogen") || strings.Contains(lowerModel, "-helium")) {
				thinkingLevel = "XHIGH"
			}
		}
		// Initial-release pro variants (minor == 0, e.g. gemini-3-pro-preview) only
		// support LOW and HIGH; MEDIUM was added in point releases such as
		// gemini-3.1-pro-preview. Round up to HIGH for the initial release only.
		if kind.IsPro() && kind.Minor() == 0 && thinkingLevel == "MEDIUM" {
			thinkingLevel = "HIGH"
		}
		return &apitypes.GeminiThinkingConfig{ThinkingLevel: thinkingLevel}
	}
	// gemini-2.5+ uses thinkingBudget; earlier 2.x (e.g. gemini-2.0-flash) do not
	// support thinking and are either shut down or never offered the parameter.
	if kind.Major() == 2 && kind.Minor() >= 5 {
		budget := 8192
		if b, ok := gemini25ThinkingBudgetMap[reasoningEffort]; ok {
			budget = b
		}
		return &apitypes.GeminiThinkingConfig{ThinkingBudget: &budget}
	}
	return nil
}

// gemini25ThinkingBudgetMap maps OpenAI reasoning_effort values to Gemini 2.5
// thinkingBudget token counts. Missing keys leave the budget at the default (8192).
// The LOW/MEDIUM/HIGH numeric values must match thinkingLevelBudgets in usageestimate.
var gemini25ThinkingBudgetMap = map[string]int{
	reasoningEffortLow:      1024,
	reasoningEffortMedium:   8192,
	reasoningEffortHigh:     24576,
	reasoningEffortNone:     0,
	reasoningEffortDisabled: 0,
	reasoningEffortOff:      0,
}

// openAIToolChoiceModeToGemini maps OpenAI tool_choice mode strings to their
// Gemini FunctionCallingConfig equivalents.
var openAIToolChoiceModeToGemini = map[string]string{
	"none":     "NONE",
	"auto":     "AUTO",
	"required": "ANY",
}

var detailToMediaResolution = map[string]string{
	"low":        apitypes.MediaResolutionLow,
	"high":       apitypes.MediaResolutionHigh,
	"ultra":      apitypes.MediaResolutionUltraHigh,
	"ultra_high": apitypes.MediaResolutionUltraHigh,
	"auto":       apitypes.MediaResolutionMedium,
	"":           apitypes.MediaResolutionMedium,
}

// convertDetailToMediaResolution maps an OpenAI image_url detail string to a Gemini media resolution.
// detail is lowercased and trimmed internally; unknown values map to MediaResolutionMedium.
func convertDetailToMediaResolution(detail string) string {
	normalized := strings.ToLower(strings.TrimSpace(detail))
	if resolution, ok := detailToMediaResolution[normalized]; ok {
		return resolution
	}
	return apitypes.MediaResolutionMedium
}

// convertModalitiesToGemini maps OpenAI modality strings to their Gemini equivalents.
// modalities may be empty (returns nil). Unknown modality strings are uppercased and forwarded.
// Duplicates are removed.
func convertModalitiesToGemini(modalities []string) []string {
	if len(modalities) == 0 {
		return nil
	}
	result := make([]string, 0, len(modalities))
	seen := make(map[string]struct{}, len(modalities))
	for _, modality := range modalities {
		normalized := strings.ToLower(strings.TrimSpace(modality))
		if normalized == "" {
			continue
		}
		if mapped, ok := openAIToGeminiModalities[normalized]; ok {
			normalized = mapped
		} else {
			normalized = strings.ToUpper(normalized)
		}
		if _, exists := seen[normalized]; exists {
			continue
		}
		seen[normalized] = struct{}{}
		result = append(result, normalized)
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

// mapClaudeRequestToOpenAIChatCompletions requires a non-nil typed Claude request.
func mapClaudeRequestToOpenAIChatCompletions(req *apitypes.ClaudeRequest) (*apitypes.OpenAIChatCompletionsRequest, error) {
	srcMap, err := req.ToMap()
	if err != nil {
		return nil, err
	}
	mappedObj, err := apitransform.MapClaudeMessagesToOpenAIChatCompletionsObject(apitypes.JSONObject(srcMap))
	if err != nil {
		return nil, err
	}
	var dst apitypes.OpenAIChatCompletionsRequest
	if err := dst.FromMap(mappedObj); err != nil {
		return nil, err
	}
	return &dst, nil
}

// mapGeminiGenerateContentRequestToOpenAIChatCompletions requires a non-nil typed Gemini request.
func mapGeminiGenerateContentRequestToOpenAIChatCompletions(req *apitypes.GeminiGenerateContentRequest) (*apitypes.OpenAIChatCompletionsRequest, error) {
	srcMap, err := req.ToMap()
	if err != nil {
		return nil, err
	}
	mappedObj, err := apitransform.MapGeminiGenerateContentToOpenAIChatCompletionsObject(apitypes.JSONObject(srcMap))
	if err != nil {
		return nil, err
	}
	var dst apitypes.OpenAIChatCompletionsRequest
	if err := dst.FromMap(mappedObj); err != nil {
		return nil, err
	}
	return &dst, nil
}

func parseReqMapInputObject(mode string, raw []byte) (apitypes.JSONObject, error) {
	if _, ok := allowedReqMapModes[strings.ToLower(strings.TrimSpace(mode))]; !ok {
		return nil, fmt.Errorf("unsupported req_map mode %q", mode)
	}
	var obj any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, fmt.Errorf("parse json object: %w", err)
	}
	root, _ := obj.(map[string]any)
	if root == nil {
		return nil, fmt.Errorf("json is not an object")
	}
	return apitypes.JSONObject(root), nil
}

func marshalBody(originalBody []byte, out map[string]any, contentType string) ([]byte, error) {
	if out == nil || requestcanon.IsMultipartFormData(contentType) {
		return originalBody, nil
	}
	return json.Marshal(out)
}
