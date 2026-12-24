package apitypes

import (
	"fmt"
	"strings"
)

const (
	MediaResolutionLow       = "MEDIA_RESOLUTION_LOW"
	MediaResolutionMedium    = "MEDIA_RESOLUTION_MEDIUM"
	MediaResolutionHigh      = "MEDIA_RESOLUTION_HIGH"
	MediaResolutionUltraHigh = "MEDIA_RESOLUTION_ULTRA_HIGH"
)

type ChatRequest struct {
	Contents          []ChatContent        `json:"contents"`
	SafetySettings    []ChatSafetySettings `json:"safety_settings,omitempty"`
	GenerationConfig  ChatGenerationConfig `json:"generationConfig,omitempty"`
	Tools             []ChatTools          `json:"tools,omitempty"`
	SystemInstruction *ChatContent         `json:"system_instruction,omitempty"`
	ToolConfig        *ToolConfig          `json:"toolConfig,omitempty"`
}

func (r *ChatRequest) GetPrompt() string {
	builder := strings.Builder{}
	appendParts := func(parts []Part) {
		for _, part := range parts {
			if part.Text != "" {
				_, _ = builder.WriteString(part.Text)
			}
		}
	}
	for i := range r.Contents {
		role := strings.ToLower(r.Contents[i].Role)
		if role == "" || role == "user" {
			appendParts(r.Contents[i].Parts)
		}
	}
	if r.SystemInstruction != nil {
		appendParts(r.SystemInstruction.Parts)
	}
	return builder.String()
}

func (r *ChatRequest) FromMap(m map[string]any) error {
	var err error
	if err = decodeListFromMapField(m, "contents", &r.Contents); err != nil {
		return err
	}
	if err = decodeListFromMapField(m, "safety_settings", &r.SafetySettings); err != nil {
		return err
	}
	if err = decodeFromMapField(m, "generationConfig", &r.GenerationConfig); err != nil {
		return err
	}
	if err = decodeListFromMapField(m, "tools", &r.Tools); err != nil {
		return err
	}
	if err = decodePtrFromMapField(m, "system_instruction", &r.SystemInstruction); err != nil {
		return err
	}
	return decodePtrFromMapField(m, "toolConfig", &r.ToolConfig)
}

func (r *ChatRequest) ToMap() (map[string]any, error) {
	out := map[string]any{}
	contents, err := listToMaps(r.Contents)
	if err != nil {
		return nil, err
	}
	out["contents"] = contents
	if len(r.SafetySettings) > 0 {
		safetySettings, err := listToMaps(r.SafetySettings)
		if err != nil {
			return nil, err
		}
		out["safety_settings"] = safetySettings
	}
	if generationConfig, err := r.GenerationConfig.ToMap(); err != nil {
		return nil, err
	} else if len(generationConfig) > 0 {
		out["generationConfig"] = generationConfig
	}
	if len(r.Tools) > 0 {
		tools, err := listToMaps(r.Tools)
		if err != nil {
			return nil, err
		}
		out["tools"] = tools
	}
	if r.SystemInstruction != nil {
		systemInstruction, err := r.SystemInstruction.ToMap()
		if err != nil {
			return nil, err
		}
		out["system_instruction"] = systemInstruction
	}
	if r.ToolConfig != nil {
		toolConfig, err := r.ToolConfig.ToMap()
		if err != nil {
			return nil, err
		}
		out["toolConfig"] = toolConfig
	}
	return out, nil
}

type EmbeddingRequest struct {
	Model                string      `json:"model"`
	Content              ChatContent `json:"content"`
	TaskType             string      `json:"taskType,omitempty"`
	Title                string      `json:"title,omitempty"`
	OutputDimensionality int         `json:"outputDimensionality,omitempty"`
}

func (r *EmbeddingRequest) FromMap(m map[string]any) error {
	var err error
	r.Model, err = stringValue(m, "model")
	if err != nil {
		return err
	}
	if err = decodeFromMapField(m, "content", &r.Content); err != nil {
		return err
	}
	r.TaskType, err = stringValue(m, "taskType")
	if err != nil {
		return err
	}
	r.Title, err = stringValue(m, "title")
	if err != nil {
		return err
	}
	r.OutputDimensionality, err = intValue(m, "outputDimensionality")
	return err
}

func (r *EmbeddingRequest) ToMap() (map[string]any, error) {
	content, err := r.Content.ToMap()
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"model":   r.Model,
		"content": content,
	}
	setMapString(out, "taskType", r.TaskType)
	setMapString(out, "title", r.Title)
	setMapInt(out, "outputDimensionality", r.OutputDimensionality)
	return out, nil
}

type BatchEmbeddingRequest struct {
	Requests []EmbeddingRequest `json:"requests"`
}

func (r *BatchEmbeddingRequest) FromMap(m map[string]any) error {
	return decodeListFromMapField(m, "requests", &r.Requests)
}

func (r *BatchEmbeddingRequest) ToMap() (map[string]any, error) {
	requests, err := listToMaps(r.Requests)
	if err != nil {
		return nil, err
	}
	return map[string]any{"requests": requests}, nil
}

type EmbeddingData struct {
	Values []float64 `json:"values"`
}

func (d *EmbeddingData) FromMap(m map[string]any) error {
	values, ok := mapValue(m, "values")
	if !ok || values == nil {
		d.Values = nil
		return nil
	}
	items, ok := values.([]any)
	if !ok {
		return fmt.Errorf("values must be []any, got %T", values)
	}
	out := make([]float64, 0, len(items))
	for _, item := range items {
		v, err := toFloat64(item)
		if err != nil {
			return err
		}
		out = append(out, v)
	}
	d.Values = out
	return nil
}

func (d *EmbeddingData) ToMap() (map[string]any, error) {
	values := make([]any, 0, len(d.Values))
	for _, v := range d.Values {
		values = append(values, v)
	}
	return map[string]any{"values": values}, nil
}

type EmbeddingResponse struct {
	Embeddings    []EmbeddingData `json:"embeddings"`
	Error         *Error          `json:"error,omitempty"`
	UsageMetadata *UsageMetadata  `json:"usageMetadata,omitempty"`
}

func (r *EmbeddingResponse) FromMap(m map[string]any) error {
	var err error
	if err = decodeListFromMapField(m, "embeddings", &r.Embeddings); err != nil {
		return err
	}
	if err = decodePtrFromMapField(m, "error", &r.Error); err != nil {
		return err
	}
	return decodePtrFromMapField(m, "usageMetadata", &r.UsageMetadata)
}

func (r *EmbeddingResponse) ToMap() (map[string]any, error) {
	out := map[string]any{}
	embeddings, err := listToMaps(r.Embeddings)
	if err != nil {
		return nil, err
	}
	out["embeddings"] = embeddings
	if r.Error != nil {
		errMap, err := r.Error.ToMap()
		if err != nil {
			return nil, err
		}
		out["error"] = errMap
	}
	if r.UsageMetadata != nil {
		usageMetadata, err := r.UsageMetadata.ToMap()
		if err != nil {
			return nil, err
		}
		out["usageMetadata"] = usageMetadata
	}
	return out, nil
}

type Error struct {
	Code    int    `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
	Status  string `json:"status,omitempty"`
}

func (e *Error) FromMap(m map[string]any) error {
	var err error
	e.Code, err = intValue(m, "code")
	if err != nil {
		return err
	}
	e.Message, err = stringValue(m, "message")
	if err != nil {
		return err
	}
	e.Status, err = stringValue(m, "status")
	return err
}

func (e *Error) ToMap() (map[string]any, error) {
	out := map[string]any{}
	setMapInt(out, "code", e.Code)
	setMapString(out, "message", e.Message)
	setMapString(out, "status", e.Status)
	return out, nil
}

type InlineData struct {
	MimeType string `json:"mimeType"`
	Data     string `json:"data"`
}

// FileData references a file uploaded via the Files API.
type FileData struct {
	FileURI  string `json:"fileUri"`
	MIMEType string `json:"mimeType,omitempty"`
}

// ExecutableCode is generated by the model when the code-execution tool is active.
type ExecutableCode struct {
	Language string `json:"language,omitempty"`
	Code     string `json:"code"`
}

// CodeExecutionResult carries the output of a code-execution tool invocation.
// Outcome is one of OUTCOME_OK, OUTCOME_FAILED, OUTCOME_DEADLINE_EXCEEDED.
type CodeExecutionResult struct {
	Outcome string `json:"outcome,omitempty"`
	Output  string `json:"output,omitempty"`
}

// ServerToolCall is a server-side tool invocation (e.g. Google Search, Maps).
// Distinct from FunctionCall which is for user-defined client-side functions.
type ServerToolCall struct {
	ID    string `json:"id,omitempty"`
	Name  string `json:"name,omitempty"`
	Input any    `json:"input,omitempty"`
}

// ServerToolResponse carries the result of a server-side tool invocation.
type ServerToolResponse struct {
	ID     string `json:"id,omitempty"`
	Name   string `json:"name,omitempty"`
	Output any    `json:"output,omitempty"`
}

func (d *InlineData) FromMap(m map[string]any) error {
	var err error
	d.MimeType, err = stringValue(m, "mimeType")
	if err != nil {
		return err
	}
	d.Data, err = stringValue(m, "data")
	return err
}

func (d *InlineData) ToMap() (map[string]any, error) {
	return map[string]any{
		"mimeType": d.MimeType,
		"data":     d.Data,
	}, nil
}

func (d *FileData) FromMap(m map[string]any) error {
	var err error
	d.FileURI, err = stringValue(m, "fileUri")
	if err != nil {
		return err
	}
	d.MIMEType, err = stringValue(m, "mimeType")
	return err
}

func (d *FileData) ToMap() (map[string]any, error) {
	out := map[string]any{"fileUri": d.FileURI}
	setMapString(out, "mimeType", d.MIMEType)
	return out, nil
}

func (e *ExecutableCode) FromMap(m map[string]any) error {
	var err error
	e.Language, err = stringValue(m, "language")
	if err != nil {
		return err
	}
	e.Code, err = stringValue(m, "code")
	return err
}

func (e *ExecutableCode) ToMap() (map[string]any, error) {
	out := map[string]any{"code": e.Code}
	setMapString(out, "language", e.Language)
	return out, nil
}

func (r *CodeExecutionResult) FromMap(m map[string]any) error {
	var err error
	r.Outcome, err = stringValue(m, "outcome")
	if err != nil {
		return err
	}
	r.Output, err = stringValue(m, "output")
	return err
}

func (r *CodeExecutionResult) ToMap() (map[string]any, error) {
	out := map[string]any{}
	setMapString(out, "outcome", r.Outcome)
	setMapString(out, "output", r.Output)
	return out, nil
}

func (t *ServerToolCall) FromMap(m map[string]any) error {
	var err error
	t.ID, err = stringValue(m, "id")
	if err != nil {
		return err
	}
	t.Name, err = stringValue(m, "name")
	if err != nil {
		return err
	}
	t.Input, _ = mapValue(m, "input")
	return nil
}

func (t *ServerToolCall) ToMap() (map[string]any, error) {
	out := map[string]any{}
	setMapString(out, "id", t.ID)
	setMapString(out, "name", t.Name)
	if t.Input != nil {
		out["input"] = t.Input
	}
	return out, nil
}

func (t *ServerToolResponse) FromMap(m map[string]any) error {
	var err error
	t.ID, err = stringValue(m, "id")
	if err != nil {
		return err
	}
	t.Name, err = stringValue(m, "name")
	if err != nil {
		return err
	}
	t.Output, _ = mapValue(m, "output")
	return nil
}

func (t *ServerToolResponse) ToMap() (map[string]any, error) {
	out := map[string]any{}
	setMapString(out, "id", t.ID)
	setMapString(out, "name", t.Name)
	if t.Output != nil {
		out["output"] = t.Output
	}
	return out, nil
}

type FunctionCall struct {
	FunctionName string `json:"name"`
	Arguments    any    `json:"args"`
	// ID is the opaque call identifier assigned by Gemini (e.g. "call_17190684484713682458").
	// It is optional — not all models include it — and is preserved for round-trip fidelity.
	ID string `json:"id,omitempty"`
}

func (f *FunctionCall) FromMap(m map[string]any) error {
	var err error
	f.FunctionName, err = stringValue(m, "name")
	if err != nil {
		return err
	}
	f.Arguments, _ = mapValue(m, "args")
	f.ID, _ = stringValue(m, "id")
	return nil
}

func (f *FunctionCall) ToMap() (map[string]any, error) {
	out := map[string]any{"name": f.FunctionName}
	if f.Arguments != nil {
		out["args"] = f.Arguments
	}
	if f.ID != "" {
		out["id"] = f.ID
	}
	return out, nil
}

// FunctionResponse carries a function result back to the model in a user-role Part.
// ID must match the FunctionCall.ID when the call carried one; omit for calls without IDs.
type FunctionResponse struct {
	Name     string `json:"name"`
	Response any    `json:"response"`
	// ID matches the FunctionCall.ID from the corresponding model turn.
	ID string `json:"id,omitempty"`
}

func (f *FunctionResponse) FromMap(m map[string]any) error {
	var err error
	f.Name, err = stringValue(m, "name")
	if err != nil {
		return err
	}
	f.Response, _ = mapValue(m, "response")
	f.ID, _ = stringValue(m, "id")
	return nil
}

func (f *FunctionResponse) ToMap() (map[string]any, error) {
	out := map[string]any{"name": f.Name}
	if f.Response != nil {
		out["response"] = f.Response
	}
	if f.ID != "" {
		out["id"] = f.ID
	}
	return out, nil
}

type Part struct {
	Text                string               `json:"text,omitempty"`
	InlineData          *InlineData          `json:"inlineData,omitempty"`
	FileData            *FileData            `json:"fileData,omitempty"`
	FunctionCall        *FunctionCall        `json:"functionCall,omitempty"`
	FunctionResponse    *FunctionResponse    `json:"functionResponse,omitempty"`
	ExecutableCode      *ExecutableCode      `json:"executableCode,omitempty"`
	CodeExecutionResult *CodeExecutionResult `json:"codeExecutionResult,omitempty"`
	ToolCall            *ServerToolCall      `json:"toolCall,omitempty"`
	ToolResponse        *ServerToolResponse  `json:"toolResponse,omitempty"`
	Thought             bool                 `json:"thought,omitempty"`
	ThoughtSignature    string               `json:"thoughtSignature,omitempty"`
	MediaResolution     string               `json:"mediaResolution,omitempty"`
}

func (p *Part) FromMap(m map[string]any) error {
	var err error
	p.Text, err = stringValue(m, "text")
	if err != nil {
		return err
	}
	if err = decodePtrFromMapField(m, "inlineData", &p.InlineData); err != nil {
		return err
	}
	if err = decodePtrFromMapField(m, "fileData", &p.FileData); err != nil {
		return err
	}
	if err = decodePtrFromMapField(m, "functionCall", &p.FunctionCall); err != nil {
		return err
	}
	if err = decodePtrFromMapField(m, "functionResponse", &p.FunctionResponse); err != nil {
		return err
	}
	if err = decodePtrFromMapField(m, "executableCode", &p.ExecutableCode); err != nil {
		return err
	}
	if err = decodePtrFromMapField(m, "codeExecutionResult", &p.CodeExecutionResult); err != nil {
		return err
	}
	if err = decodePtrFromMapField(m, "toolCall", &p.ToolCall); err != nil {
		return err
	}
	if err = decodePtrFromMapField(m, "toolResponse", &p.ToolResponse); err != nil {
		return err
	}
	p.Thought, err = boolValue(m, "thought")
	if err != nil {
		return err
	}
	p.ThoughtSignature, err = stringValue(m, "thoughtSignature")
	if err != nil {
		return err
	}
	p.MediaResolution, err = stringValue(m, "mediaResolution")
	return err
}

func (p *Part) ToMap() (map[string]any, error) {
	out := map[string]any{}
	setMapString(out, "text", p.Text)
	if p.InlineData != nil {
		inlineData, err := p.InlineData.ToMap()
		if err != nil {
			return nil, err
		}
		out["inlineData"] = inlineData
	}
	if p.FileData != nil {
		fileData, err := p.FileData.ToMap()
		if err != nil {
			return nil, err
		}
		out["fileData"] = fileData
	}
	if p.FunctionCall != nil {
		functionCall, err := p.FunctionCall.ToMap()
		if err != nil {
			return nil, err
		}
		out["functionCall"] = functionCall
	}
	if p.FunctionResponse != nil {
		functionResponse, err := p.FunctionResponse.ToMap()
		if err != nil {
			return nil, err
		}
		out["functionResponse"] = functionResponse
	}
	if p.ExecutableCode != nil {
		executableCode, err := p.ExecutableCode.ToMap()
		if err != nil {
			return nil, err
		}
		out["executableCode"] = executableCode
	}
	if p.CodeExecutionResult != nil {
		codeExecutionResult, err := p.CodeExecutionResult.ToMap()
		if err != nil {
			return nil, err
		}
		out["codeExecutionResult"] = codeExecutionResult
	}
	if p.ToolCall != nil {
		toolCall, err := p.ToolCall.ToMap()
		if err != nil {
			return nil, err
		}
		out["toolCall"] = toolCall
	}
	if p.ToolResponse != nil {
		toolResponse, err := p.ToolResponse.ToMap()
		if err != nil {
			return nil, err
		}
		out["toolResponse"] = toolResponse
	}
	if p.Thought {
		out["thought"] = true
	}
	setMapString(out, "thoughtSignature", p.ThoughtSignature)
	setMapString(out, "mediaResolution", p.MediaResolution)
	return out, nil
}

type ChatContent struct {
	Role  string `json:"role,omitempty"`
	Parts []Part `json:"parts"`
}

func (c *ChatContent) FromMap(m map[string]any) error {
	var err error
	c.Role, err = stringValue(m, "role")
	if err != nil {
		return err
	}
	return decodeListFromMapField(m, "parts", &c.Parts)
}

func (c *ChatContent) ToMap() (map[string]any, error) {
	parts, err := listToMaps(c.Parts)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"parts": parts}
	setMapString(out, "role", c.Role)
	return out, nil
}

// GenerateContentStreamResponse models one Gemini SSE data payload returned by
// streamGenerateContent endpoints.
type GenerateContentStreamResponse struct {
	Candidates    []GenerateContentCandidate `json:"candidates,omitempty"`
	UsageMetadata *UsageMetadata             `json:"usageMetadata,omitempty"`
	ModelVersion  string                     `json:"modelVersion,omitempty"`
	Model         string                     `json:"model,omitempty"`
}

// GenerateContentCandidate is a streamed candidate unit in Gemini responses.
type GenerateContentCandidate struct {
	Content      ChatContent `json:"content"`
	FinishReason string      `json:"finishReason,omitempty"`
	Index        int         `json:"index,omitempty"`
}

type ChatSafetySettings struct {
	Category  string `json:"category"`
	Threshold string `json:"threshold"`
}

func (s *ChatSafetySettings) FromMap(m map[string]any) error {
	var err error
	s.Category, err = stringValue(m, "category")
	if err != nil {
		return err
	}
	s.Threshold, err = stringValue(m, "threshold")
	return err
}

func (s *ChatSafetySettings) ToMap() (map[string]any, error) {
	return map[string]any{
		"category":  s.Category,
		"threshold": s.Threshold,
	}, nil
}

type ChatTools struct {
	FunctionDeclarations any `json:"function_declarations,omitempty"`
}

func (t *ChatTools) FromMap(m map[string]any) error {
	t.FunctionDeclarations, _ = mapValue(m, "function_declarations")
	return nil
}

func (t *ChatTools) ToMap() (map[string]any, error) {
	out := map[string]any{}
	if t.FunctionDeclarations != nil {
		out["function_declarations"] = t.FunctionDeclarations
	}
	return out, nil
}

// FunctionCallingConfig sets the tool calling mode for a Gemini request.
// Mode is one of AUTO, ANY, NONE.
type FunctionCallingConfig struct {
	Mode                 string   `json:"mode,omitempty"`
	AllowedFunctionNames []string `json:"allowedFunctionNames,omitempty"`
}

func (c *FunctionCallingConfig) FromMap(m map[string]any) error {
	var err error
	c.Mode, err = stringValue(m, "mode")
	if err != nil {
		return err
	}
	c.AllowedFunctionNames, err = stringSliceValue(m, "allowedFunctionNames")
	return err
}

func (c *FunctionCallingConfig) ToMap() (map[string]any, error) {
	out := map[string]any{}
	setMapString(out, "mode", c.Mode)
	setMapStringSlice(out, "allowedFunctionNames", c.AllowedFunctionNames)
	return out, nil
}

// ToolConfig configures tool calling behavior in a Gemini request.
type ToolConfig struct {
	FunctionCallingConfig *FunctionCallingConfig `json:"functionCallingConfig,omitempty"`
}

func (t *ToolConfig) FromMap(m map[string]any) error {
	return decodePtrFromMapField(m, "functionCallingConfig", &t.FunctionCallingConfig)
}

func (t *ToolConfig) ToMap() (map[string]any, error) {
	out := map[string]any{}
	if t.FunctionCallingConfig != nil {
		cfg, err := t.FunctionCallingConfig.ToMap()
		if err != nil {
			return nil, err
		}
		out["functionCallingConfig"] = cfg
	}
	return out, nil
}

type ImageConfig struct {
	AspectRatio string `json:"aspectRatio,omitempty"`
	ImageSize   string `json:"imageSize,omitempty"`
}

func (c *ImageConfig) FromMap(m map[string]any) error {
	var err error
	c.AspectRatio, err = stringValue(m, "aspectRatio")
	if err != nil {
		return err
	}
	c.ImageSize, err = stringValue(m, "imageSize")
	return err
}

func (c *ImageConfig) ToMap() (map[string]any, error) {
	out := map[string]any{}
	setMapString(out, "aspectRatio", c.AspectRatio)
	setMapString(out, "imageSize", c.ImageSize)
	return out, nil
}

type GeminiThinkingConfig struct {
	ThinkingLevel   string `json:"thinkingLevel,omitempty"`
	ThinkingBudget  *int   `json:"thinkingBudget,omitempty"`
	IncludeThoughts *bool  `json:"includeThoughts,omitempty"`
}

func (c *GeminiThinkingConfig) FromMap(m map[string]any) error {
	var err error
	c.ThinkingLevel, err = stringValue(m, "thinkingLevel")
	if err != nil {
		return err
	}
	c.ThinkingBudget, err = intPtrValue(m, "thinkingBudget")
	if err != nil {
		return err
	}
	c.IncludeThoughts, err = boolPtrValue(m, "includeThoughts")
	return err
}

func (c *GeminiThinkingConfig) ToMap() (map[string]any, error) {
	out := map[string]any{}
	setMapString(out, "thinkingLevel", c.ThinkingLevel)
	if c.ThinkingBudget != nil {
		out["thinkingBudget"] = *c.ThinkingBudget
	}
	if c.IncludeThoughts != nil {
		out["includeThoughts"] = *c.IncludeThoughts
	}
	return out, nil
}

type ChatGenerationConfig struct {
	ResponseMimeType   string                `json:"responseMimeType,omitempty"`
	ResponseModalities []string              `json:"responseModalities,omitempty"`
	ResponseSchema     any                   `json:"responseSchema,omitempty"`
	ImageConfig        *ImageConfig          `json:"imageConfig,omitempty"`
	ThinkingConfig     *GeminiThinkingConfig `json:"thinkingConfig,omitempty"`
	MediaResolution    string                `json:"mediaResolution,omitempty"`
	Temperature        *float64              `json:"temperature,omitempty"`
	TopP               *float64              `json:"topP,omitempty"`
	TopK               float64               `json:"topK,omitempty"`
	MaxOutputTokens    int                   `json:"maxOutputTokens,omitempty"`
	CandidateCount     int                   `json:"candidateCount,omitempty"`
	StopSequences      []string              `json:"stopSequences,omitempty"`
}

func (c *ChatGenerationConfig) FromMap(m map[string]any) error {
	var err error
	c.ResponseMimeType, err = stringValue(m, "responseMimeType")
	if err != nil {
		return err
	}
	c.ResponseModalities, err = stringSliceValue(m, "responseModalities")
	if err != nil {
		return err
	}
	c.ResponseSchema, _ = mapValue(m, "responseSchema")
	if err = decodePtrFromMapField(m, "imageConfig", &c.ImageConfig); err != nil {
		return err
	}
	if err = decodePtrFromMapField(m, "thinkingConfig", &c.ThinkingConfig); err != nil {
		return err
	}
	c.MediaResolution, err = stringValue(m, "mediaResolution")
	if err != nil {
		return err
	}
	c.Temperature, err = floatPtrValue(m, "temperature")
	if err != nil {
		return err
	}
	c.TopP, err = floatPtrValue(m, "topP")
	if err != nil {
		return err
	}
	c.TopK, err = floatValue(m, "topK")
	if err != nil {
		return err
	}
	c.MaxOutputTokens, err = intValue(m, "maxOutputTokens")
	if err != nil {
		return err
	}
	c.CandidateCount, err = intValue(m, "candidateCount")
	if err != nil {
		return err
	}
	c.StopSequences, err = stringSliceValue(m, "stopSequences")
	return err
}

func (c *ChatGenerationConfig) ToMap() (map[string]any, error) {
	out := map[string]any{}
	setMapString(out, "responseMimeType", c.ResponseMimeType)
	setMapStringSlice(out, "responseModalities", c.ResponseModalities)
	if c.ResponseSchema != nil {
		out["responseSchema"] = c.ResponseSchema
	}
	if c.ImageConfig != nil {
		imageConfig, err := c.ImageConfig.ToMap()
		if err != nil {
			return nil, err
		}
		out["imageConfig"] = imageConfig
	}
	if c.ThinkingConfig != nil {
		thinkingConfig, err := c.ThinkingConfig.ToMap()
		if err != nil {
			return nil, err
		}
		out["thinkingConfig"] = thinkingConfig
	}
	setMapString(out, "mediaResolution", c.MediaResolution)
	if c.Temperature != nil {
		out["temperature"] = *c.Temperature
	}
	if c.TopP != nil {
		out["topP"] = *c.TopP
	}
	if c.TopK != 0 {
		out["topK"] = c.TopK
	}
	setMapInt(out, "maxOutputTokens", c.MaxOutputTokens)
	setMapInt(out, "candidateCount", c.CandidateCount)
	setMapStringSlice(out, "stopSequences", c.StopSequences)
	return out, nil
}

// UsageMetadata holds token accounting returned by the Gemini generateContent API.
// ToolUsePromptTokenCount is a separate additive component: the Gemini formula is
// totalTokenCount = promptTokenCount + toolUsePromptTokenCount + candidatesTokenCount + thoughtsTokenCount.
type UsageMetadata struct {
	PromptTokenCount           int                  `json:"promptTokenCount"`
	CandidatesTokenCount       int                  `json:"candidatesTokenCount"`
	TotalTokenCount            int                  `json:"totalTokenCount"`
	ThoughtsTokenCount         int                  `json:"thoughtsTokenCount,omitempty"`
	CachedContentTokenCount    int                  `json:"cachedContentTokenCount,omitempty"`
	ToolUsePromptTokenCount    int                  `json:"toolUsePromptTokenCount,omitempty"`
	PromptTokensDetails        []ModalityTokenCount `json:"promptTokensDetails,omitempty"`
	CandidatesTokensDetails    []ModalityTokenCount `json:"candidatesTokensDetails,omitempty"`
	ToolUsePromptTokensDetails []ModalityTokenCount `json:"toolUsePromptTokensDetails,omitempty"`
	CacheTokensDetails         []ModalityTokenCount `json:"cacheTokensDetails,omitempty"`
}

func (u *UsageMetadata) FromMap(m map[string]any) error {
	var err error
	u.PromptTokenCount, err = intValue(m, "promptTokenCount")
	if err != nil {
		return err
	}
	u.CandidatesTokenCount, err = intValue(m, "candidatesTokenCount")
	if err != nil {
		return err
	}
	u.TotalTokenCount, err = intValue(m, "totalTokenCount")
	if err != nil {
		return err
	}
	u.ThoughtsTokenCount, err = intValue(m, "thoughtsTokenCount")
	if err != nil {
		return err
	}
	u.CachedContentTokenCount, err = intValue(m, "cachedContentTokenCount")
	if err != nil {
		return err
	}
	u.ToolUsePromptTokenCount, err = intValue(m, "toolUsePromptTokenCount")
	if err != nil {
		return err
	}
	if err = decodeListFromMapField(m, "promptTokensDetails", &u.PromptTokensDetails); err != nil {
		return err
	}
	if err = decodeListFromMapField(m, "candidatesTokensDetails", &u.CandidatesTokensDetails); err != nil {
		return err
	}
	if err = decodeListFromMapField(m, "toolUsePromptTokensDetails", &u.ToolUsePromptTokensDetails); err != nil {
		return err
	}
	return decodeListFromMapField(m, "cacheTokensDetails", &u.CacheTokensDetails)
}

func (u *UsageMetadata) ToMap() (map[string]any, error) {
	out := map[string]any{
		"promptTokenCount":     u.PromptTokenCount,
		"candidatesTokenCount": u.CandidatesTokenCount,
		"totalTokenCount":      u.TotalTokenCount,
	}
	setMapInt(out, "thoughtsTokenCount", u.ThoughtsTokenCount)
	setMapInt(out, "cachedContentTokenCount", u.CachedContentTokenCount)
	setMapInt(out, "toolUsePromptTokenCount", u.ToolUsePromptTokenCount)
	if len(u.PromptTokensDetails) > 0 {
		promptTokensDetails, err := listToMaps(u.PromptTokensDetails)
		if err != nil {
			return nil, err
		}
		out["promptTokensDetails"] = promptTokensDetails
	}
	if len(u.CandidatesTokensDetails) > 0 {
		candidatesTokensDetails, err := listToMaps(u.CandidatesTokensDetails)
		if err != nil {
			return nil, err
		}
		out["candidatesTokensDetails"] = candidatesTokensDetails
	}
	if len(u.ToolUsePromptTokensDetails) > 0 {
		toolUsePromptTokensDetails, err := listToMaps(u.ToolUsePromptTokensDetails)
		if err != nil {
			return nil, err
		}
		out["toolUsePromptTokensDetails"] = toolUsePromptTokensDetails
	}
	if len(u.CacheTokensDetails) > 0 {
		cacheTokensDetails, err := listToMaps(u.CacheTokensDetails)
		if err != nil {
			return nil, err
		}
		out["cacheTokensDetails"] = cacheTokensDetails
	}
	return out, nil
}

type ModalityTokenCount struct {
	Modality   string `json:"modality"`
	TokenCount int    `json:"tokenCount"`
}

func (m *ModalityTokenCount) FromMap(v map[string]any) error {
	var err error
	m.Modality, err = stringValue(v, "modality")
	if err != nil {
		return err
	}
	m.TokenCount, err = intValue(v, "tokenCount")
	return err
}

func (m *ModalityTokenCount) ToMap() (map[string]any, error) {
	return map[string]any{
		"modality":   m.Modality,
		"tokenCount": m.TokenCount,
	}, nil
}

type GeminiGenerateContentRequest = ChatRequest

// mapFieldDecoder is the pointer-receiver constraint for FromMap shared by all Gemini sub-types.
type mapFieldDecoder[T any] interface {
	*T
	FromMap(map[string]any) error
}

// mapFieldEncoder is the pointer-receiver constraint for ToMap shared by all Gemini sub-types.
type mapFieldEncoder[T any] interface {
	*T
	ToMap() (map[string]any, error)
}

// decodePtrFromMapField decodes the named field of m into *dst.
// Sets *dst = nil when the field is absent or null.
// Allocates a new T only if *dst is nil; otherwise populates the existing value in place.
// T must be a concrete Gemini sub-type whose pointer receiver implements FromMap.
func decodePtrFromMapField[T any, PT mapFieldDecoder[T]](m map[string]any, key string, dst *PT) error {
	v, ok := mapValue(m, key)
	if !ok || v == nil {
		*dst = nil
		return nil
	}
	mv, ok := v.(map[string]any)
	if !ok {
		return fmt.Errorf("%s must be map[string]any, got %T", key, v)
	}
	if *dst == nil {
		*dst = PT(new(T))
	}
	return (*dst).FromMap(mv)
}

// decodeFromMapField decodes the named field of m into *dst.
// Leaves *dst unchanged when the field is absent or null.
// T must be a concrete Gemini sub-type whose pointer receiver implements FromMap.
func decodeFromMapField[T any, PT mapFieldDecoder[T]](m map[string]any, key string, dst *T) error {
	v, ok := mapValue(m, key)
	if !ok || v == nil {
		return nil
	}
	mv, ok := v.(map[string]any)
	if !ok {
		return fmt.Errorf("%s must be map[string]any, got %T", key, v)
	}
	return PT(dst).FromMap(mv)
}

// decodeListFromMapField decodes the named field of m as a list of T into *dst.
// Sets *dst = nil when the field is absent or null.
// T must be a concrete Gemini sub-type whose pointer receiver implements FromMap.
func decodeListFromMapField[T any, PT mapFieldDecoder[T]](m map[string]any, key string, dst *[]T) error {
	items, err := mapListValue(m, key)
	if err != nil {
		return err
	}
	out := make([]T, 0, len(items))
	for _, item := range items {
		var v T
		if err := PT(&v).FromMap(item); err != nil {
			return err
		}
		out = append(out, v)
	}
	*dst = out
	return nil
}

// listToMaps converts a slice of T to a []any of map[string]any by calling ToMap on each element.
// T must be a concrete Gemini sub-type whose pointer receiver implements ToMap.
func listToMaps[T any, PT mapFieldEncoder[T]](items []T) ([]any, error) {
	out := make([]any, 0, len(items))
	for i := range items {
		mv, err := PT(&items[i]).ToMap()
		if err != nil {
			return nil, err
		}
		out = append(out, mv)
	}
	return out, nil
}
