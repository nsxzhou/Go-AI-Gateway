package relay

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"strings"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/domain"
)

// ParsedInboundRequest captures validated control metadata plus the raw JSON object map
// so same-protocol passthrough preserves arbitrary OpenAI extension fields.
type ParsedInboundRequest struct {
	Endpoint        string
	Model           string
	Stream          bool
	MaxOutputTokens int32
	RawBody         []byte
	rawFields       map[string]json.RawMessage
}

// ParseInboundRequest reads up to maxBodyBytes and validates protocol-agnostic and stateless constraints.
func ParseInboundRequest(endpoint string, body io.Reader, maxBodyBytes int64, defaultMaxOutput int32) (*ParsedInboundRequest, error) {
	if body == nil {
		return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, "request body is required")
	}
	if maxBodyBytes <= 0 {
		maxBodyBytes = 4 << 20
	}
	rawBody, err := io.ReadAll(io.LimitReader(body, maxBodyBytes+1))
	if err != nil {
		return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, "failed to read request body")
	}
	if int64(len(rawBody)) > maxBodyBytes {
		return nil, NewGatewayError(http.StatusRequestEntityTooLarge, ErrTypeInvalidRequest, ErrCodeRequestTooLarge, "request body exceeds maximum allowed size")
	}

	var rawFields map[string]json.RawMessage
	if err := json.Unmarshal(rawBody, &rawFields); err != nil || rawFields == nil {
		return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, "request body must be a valid JSON object")
	}

	modelName, ok, err := readOptionalString(rawFields, "model")
	if err != nil || !ok || strings.TrimSpace(modelName) == "" {
		return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, "field 'model' must be a non-empty string")
	}

	streamVal, _, err := readOptionalBool(rawFields, "stream")
	if err != nil {
		return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, "field 'stream' must be a boolean")
	}

	if endpoint == domain.EndpointResponses {
		if err := validateStatelessResponses(rawFields); err != nil {
			return nil, err
		}
	}

	maxOut, err := resolveMaxOutputTokens(endpoint, rawFields, defaultMaxOutput)
	if err != nil {
		return nil, err
	}

	return &ParsedInboundRequest{
		Endpoint:        endpoint,
		Model:           strings.TrimSpace(modelName),
		Stream:          streamVal,
		MaxOutputTokens: maxOut,
		RawBody:         rawBody,
		rawFields:       rawFields,
	}, nil
}

// BuildUpstreamPayload prepares the outbound JSON body and indicates whether cross-protocol translation is active.
func (r *ParsedInboundRequest) BuildUpstreamPayload(target UpstreamTarget) (payload []byte, translatedToResponses bool, err error) {
	if r.Endpoint == domain.EndpointChatCompletions {
		if target.ProtocolMode != domain.ProtocolChatCompletionsOnly && target.ProtocolMode != domain.ProtocolDual {
			return nil, false, NewGatewayError(http.StatusBadGateway, ErrTypeUpstream, ErrCodeUpstreamError, "selected channel does not support /v1/chat/completions")
		}
		out, err := buildSameProtocolPayload(r.rawFields, target.UpstreamModel, r.Stream, true)
		return out, false, err
	}

	if r.Endpoint == domain.EndpointResponses {
		if target.ProtocolMode == domain.ProtocolResponsesOnly || target.ProtocolMode == domain.ProtocolDual {
			out, err := buildSameProtocolPayload(r.rawFields, target.UpstreamModel, r.Stream, false)
			return out, false, err
		}
		if target.ProtocolMode == domain.ProtocolChatCompletionsOnly {
			canonical, err := translateResponsesToCanonical(r.rawFields, target.UpstreamModel, r.Stream)
			if err != nil {
				return nil, false, err
			}
			out, err := json.Marshal(canonical)
			if err != nil {
				return nil, false, NewGatewayError(http.StatusInternalServerError, ErrTypeServer, ErrCodeInternalError, "failed to encode translated request")
			}
			return out, true, nil
		}
	}

	return nil, false, NewGatewayError(http.StatusBadGateway, ErrTypeUpstream, ErrCodeUpstreamError, "unsupported endpoint/protocol combination")
}

func validateStatelessResponses(rawFields map[string]json.RawMessage) error {
	if rawPrev, exists := rawFields["previous_response_id"]; exists && !isJSONNull(rawPrev) {
		var prev string
		if err := json.Unmarshal(rawPrev, &prev); err != nil || strings.TrimSpace(prev) != "" {
			return &GatewayError{
				HTTPStatus: http.StatusBadRequest,
				Type:       ErrTypeInvalidRequest,
				Code:       ErrCodeStatefulRejected,
				Param:      "previous_response_id",
				Message:    "stateless gateway does not support 'previous_response_id'; provide full conversation context in 'input'",
			}
		}
	}

	if storeVal, exists, err := readOptionalBool(rawFields, "store"); err != nil {
		return NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, "field 'store' must be a boolean")
	} else if exists && storeVal {
		return &GatewayError{
			HTTPStatus: http.StatusBadRequest,
			Type:       ErrTypeInvalidRequest,
			Code:       ErrCodeStatefulRejected,
			Param:      "store",
			Message:    "stateless gateway does not support 'store: true'",
		}
	}
	return nil
}

func resolveMaxOutputTokens(endpoint string, rawFields map[string]json.RawMessage, defaultMaxOutput int32) (int32, error) {
	if defaultMaxOutput <= 0 {
		defaultMaxOutput = 4096
	}
	keys := []string{"max_completion_tokens", "max_tokens"}
	if endpoint == domain.EndpointResponses {
		keys = []string{"max_output_tokens"}
	}
	for _, k := range keys {
		raw, exists := rawFields[k]
		if !exists || isJSONNull(raw) {
			continue
		}
		var n int32
		if err := json.Unmarshal(raw, &n); err != nil || n <= 0 {
			return 0, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, fmt.Sprintf("field '%s' must be a positive integer", k))
		}
		return n, nil
	}
	return defaultMaxOutput, nil
}

func buildSameProtocolPayload(rawFields map[string]json.RawMessage, upstreamModel string, stream bool, injectIncludeUsage bool) ([]byte, error) {
	cloned := make(map[string]json.RawMessage, len(rawFields)+1)
	maps.Copy(cloned, rawFields)

	encodedModel, err := json.Marshal(upstreamModel)
	if err != nil {
		return nil, err
	}
	cloned["model"] = encodedModel

	if injectIncludeUsage && stream {
		soMap := make(map[string]json.RawMessage)
		if rawSO, exists := cloned["stream_options"]; exists && !isJSONNull(rawSO) {
			if err := json.Unmarshal(rawSO, &soMap); err != nil || soMap == nil {
				return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, "field 'stream_options' must be a JSON object")
			}
		}
		soMap["include_usage"] = json.RawMessage("true")
		encodedSO, err := json.Marshal(soMap)
		if err != nil {
			return nil, err
		}
		cloned["stream_options"] = encodedSO
	}

	return json.Marshal(cloned)
}

func translateResponsesToCanonical(rawFields map[string]json.RawMessage, upstreamModel string, stream bool) (*CanonicalRequest, error) {
	req := &CanonicalRequest{
		Model:  upstreamModel,
		Stream: stream,
	}
	if stream {
		req.StreamOptions = &StreamOptions{IncludeUsage: true}
	}

	if instructions, ok, err := readOptionalString(rawFields, "instructions"); err != nil {
		return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, "field 'instructions' must be a string")
	} else if ok && strings.TrimSpace(instructions) != "" {
		req.Messages = append(req.Messages, CanonicalMessage{
			Role:    "system",
			Content: instructions,
		})
	}

	rawInput, hasInput := rawFields["input"]
	if !hasInput || isJSONNull(rawInput) {
		return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, "field 'input' is required")
	}
	inputMsgs, err := parseResponsesInput(rawInput)
	if err != nil {
		return nil, err
	}
	if len(inputMsgs) == 0 {
		return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, "field 'input' is required")
	}
	req.Messages = append(req.Messages, inputMsgs...)

	if rawTools, exists := rawFields["tools"]; exists && !isJSONNull(rawTools) {
		tools, err := parseResponsesTools(rawTools)
		if err != nil {
			return nil, err
		}
		req.Tools = tools
	}

	if rawChoice, exists := rawFields["tool_choice"]; exists && !isJSONNull(rawChoice) {
		choice, err := parseResponsesToolChoice(rawChoice)
		if err != nil {
			return nil, err
		}
		req.ToolChoice = choice
	}

	if rawText, exists := rawFields["text"]; exists && !isJSONNull(rawText) {
		rf, err := parseResponsesTextFormat(rawText)
		if err != nil {
			return nil, err
		}
		req.ResponseFormat = rf
	}

	if rawMax, exists := rawFields["max_output_tokens"]; exists && !isJSONNull(rawMax) {
		var n int32
		if err := json.Unmarshal(rawMax, &n); err != nil || n <= 0 {
			return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, "field 'max_output_tokens' must be a positive integer")
		}
		req.MaxTokens = &n
	}

	if rawTemp, exists := rawFields["temperature"]; exists && !isJSONNull(rawTemp) {
		var v float64
		if err := json.Unmarshal(rawTemp, &v); err != nil {
			return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, "field 'temperature' must be a number")
		}
		req.Temperature = &v
	}

	if rawTopP, exists := rawFields["top_p"]; exists && !isJSONNull(rawTopP) {
		var v float64
		if err := json.Unmarshal(rawTopP, &v); err != nil {
			return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, "field 'top_p' must be a number")
		}
		req.TopP = &v
	}

	if rawStop, exists := rawFields["stop"]; exists && !isJSONNull(rawStop) {
		var stop any
		if err := json.Unmarshal(rawStop, &stop); err != nil {
			return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, "invalid 'stop' field")
		}
		req.Stop = stop
	}

	if p, exists, err := readOptionalBool(rawFields, "parallel_tool_calls"); err != nil {
		return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, "field 'parallel_tool_calls' must be a boolean")
	} else if exists {
		req.ParallelToolCalls = &p
	}

	if user, ok, err := readOptionalString(rawFields, "user"); err != nil {
		return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, "field 'user' must be a string")
	} else if ok {
		req.User = user
	}

	return req, nil
}

func parseResponsesInput(raw json.RawMessage) ([]CanonicalMessage, error) {
	if len(raw) == 0 || isJSONNull(raw) {
		return nil, nil
	}
	var asStr string
	if json.Unmarshal(raw, &asStr) == nil {
		return []CanonicalMessage{{Role: "user", Content: asStr}}, nil
	}

	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, "field 'input' must be a string or an array of input items")
	}

	msgs := make([]CanonicalMessage, 0, len(items))
	var pendingCalls []CanonicalToolCall

	flushToolCalls := func() {
		if len(pendingCalls) == 0 {
			return
		}
		msgs = append(msgs, CanonicalMessage{
			Role:      "assistant",
			ToolCalls: pendingCalls,
		})
		pendingCalls = nil
	}

	for _, itemRaw := range items {
		var item struct {
			Type      string          `json:"type"`
			Role      string          `json:"role"`
			Content   json.RawMessage `json:"content"`
			ID        string          `json:"id"`
			CallID    string          `json:"call_id"`
			Name      string          `json:"name"`
			Arguments string          `json:"arguments"`
			Output    json.RawMessage `json:"output"`
		}
		if err := json.Unmarshal(itemRaw, &item); err != nil {
			return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, "invalid item inside 'input'")
		}

		switch item.Type {
		case "", "message":
			flushToolCalls()
			role := strings.TrimSpace(item.Role)
			if role == "" {
				role = "user"
			}
			content, err := normalizeMessageContent(item.Content)
			if err != nil {
				return nil, err
			}
			msgs = append(msgs, CanonicalMessage{
				Role:    role,
				Content: content,
			})
		case "function_call":
			callID := strings.TrimSpace(item.CallID)
			if callID == "" {
				callID = strings.TrimSpace(item.ID)
			}
			if callID == "" || strings.TrimSpace(item.Name) == "" {
				return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, "function_call item requires 'call_id' and 'name'")
			}
			pendingCalls = append(pendingCalls, CanonicalToolCall{
				ID:   callID,
				Type: "function",
				Function: CanonicalFunctionCall{
					Name:      item.Name,
					Arguments: item.Arguments,
				},
			})
		case "function_call_output":
			flushToolCalls()
			if strings.TrimSpace(item.CallID) == "" {
				return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, "function_call_output item requires 'call_id'")
			}
			outStr, err := normalizeToolOutput(item.Output)
			if err != nil {
				return nil, err
			}
			msgs = append(msgs, CanonicalMessage{
				Role:       "tool",
				ToolCallID: item.CallID,
				Content:    outStr,
			})
		case "reasoning":
			// Stateless transcript replays may include prior reasoning echo items; skip safely.
			continue
		default:
			return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, fmt.Sprintf("unsupported input item type %q for chat_completions fallback", item.Type))
		}
	}
	flushToolCalls()
	return msgs, nil
}

func normalizeMessageContent(raw json.RawMessage) (any, error) {
	if len(raw) == 0 || isJSONNull(raw) {
		return "", nil
	}
	var str string
	if json.Unmarshal(raw, &str) == nil {
		return str, nil
	}
	var parts []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &parts); err != nil {
		return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, "message 'content' must be a string or content-part array")
	}

	outParts := make([]map[string]any, 0, len(parts))
	var textOnly strings.Builder
	allText := true

	for _, p := range parts {
		pType, _, _ := readOptionalString(p, "type")
		switch pType {
		case "input_text", "output_text", "text", "":
			txt, _, err := readOptionalString(p, "text")
			if err != nil {
				return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, "content text part must contain string 'text'")
			}
			textOnly.WriteString(txt)
			outParts = append(outParts, map[string]any{"type": "text", "text": txt})
		case "input_image":
			allText = false
			if imgURL, ok, _ := readOptionalString(p, "image_url"); ok && imgURL != "" {
				outParts = append(outParts, map[string]any{
					"type":      "image_url",
					"image_url": map[string]any{"url": imgURL},
				})
			} else if rawImg, exists := p["image_url"]; exists {
				var imgObj any
				if err := json.Unmarshal(rawImg, &imgObj); err != nil {
					return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, "invalid input_image part")
				}
				outParts = append(outParts, map[string]any{"type": "image_url", "image_url": imgObj})
			} else {
				return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, "input_image requires 'image_url'")
			}
		default:
			return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, fmt.Sprintf("unsupported content part type %q for chat_completions fallback", pType))
		}
	}

	if allText {
		return textOnly.String(), nil
	}
	return outParts, nil
}

func normalizeToolOutput(raw json.RawMessage) (string, error) {
	if len(raw) == 0 || isJSONNull(raw) {
		return "", nil
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s, nil
	}
	// Preserve JSON-encoded object/array outputs verbatim as string content for Chat Completions tool role.
	return string(raw), nil
}

func parseResponsesTools(raw json.RawMessage) ([]CanonicalTool, error) {
	var rawList []struct {
		Type        string                 `json:"type"`
		Name        string                 `json:"name"`
		Description string                 `json:"description"`
		Parameters  json.RawMessage        `json:"parameters"`
		Strict      *bool                  `json:"strict"`
		Function    *CanonicalFunctionSpec `json:"function"`
	}
	if err := json.Unmarshal(raw, &rawList); err != nil {
		return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, "field 'tools' must be an array")
	}

	out := make([]CanonicalTool, 0, len(rawList))
	for _, item := range rawList {
		if item.Type != "function" {
			return nil, &GatewayError{
				HTTPStatus: http.StatusBadRequest,
				Type:       ErrTypeInvalidRequest,
				Code:       ErrCodeUnsupportedTool,
				Param:      "tools",
				Message:    fmt.Sprintf("tool type %q is not supported on chat_completions_only channels; only 'function' tools can be translated", item.Type),
			}
		}
		fn := CanonicalFunctionSpec{
			Name:        item.Name,
			Description: item.Description,
			Parameters:  item.Parameters,
			Strict:      item.Strict,
		}
		if fn.Name == "" && item.Function != nil {
			fn = *item.Function
		}
		if strings.TrimSpace(fn.Name) == "" {
			return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, "function tool must specify 'name'")
		}
		out = append(out, CanonicalTool{
			Type:     "function",
			Function: fn,
		})
	}
	return out, nil
}

func parseResponsesToolChoice(raw json.RawMessage) (any, error) {
	var asStr string
	if json.Unmarshal(raw, &asStr) == nil {
		return asStr, nil
	}
	var obj struct {
		Type     string `json:"type"`
		Name     string `json:"name"`
		Function *struct {
			Name string `json:"name"`
		} `json:"function"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, "invalid 'tool_choice' value")
	}
	if obj.Type == "function" {
		name := obj.Name
		if name == "" && obj.Function != nil {
			name = obj.Function.Name
		}
		if strings.TrimSpace(name) == "" {
			return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, "function tool_choice requires 'name'")
		}
		return map[string]any{
			"type":     "function",
			"function": map[string]string{"name": name},
		}, nil
	}
	return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeUnsupportedTool, fmt.Sprintf("tool_choice type %q is not supported on chat_completions_only channels", obj.Type))
}

func parseResponsesTextFormat(raw json.RawMessage) (*CanonicalTextFormat, error) {
	var textCfg struct {
		Format *struct {
			Type        string          `json:"type"`
			Name        string          `json:"name"`
			Description string          `json:"description"`
			Schema      json.RawMessage `json:"schema"`
			Strict      *bool           `json:"strict"`
		} `json:"format"`
	}
	if err := json.Unmarshal(raw, &textCfg); err != nil {
		return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, "invalid 'text' object")
	}
	if textCfg.Format == nil || textCfg.Format.Type == "" {
		return nil, nil
	}
	switch textCfg.Format.Type {
	case "text", "json_object":
		return &CanonicalTextFormat{Type: textCfg.Format.Type}, nil
	case "json_schema":
		name := textCfg.Format.Name
		if strings.TrimSpace(name) == "" {
			name = "response_schema"
		}
		return &CanonicalTextFormat{
			Type: "json_schema",
			JSONSchema: &CanonicalJSONSchema{
				Name:        name,
				Description: textCfg.Format.Description,
				Schema:      textCfg.Format.Schema,
				Strict:      textCfg.Format.Strict,
			},
		}, nil
	default:
		return nil, NewGatewayError(http.StatusBadRequest, ErrTypeInvalidRequest, ErrCodeInvalidRequest, fmt.Sprintf("unsupported text.format type %q", textCfg.Format.Type))
	}
}

func readOptionalString(m map[string]json.RawMessage, key string) (string, bool, error) {
	raw, exists := m[key]
	if !exists || isJSONNull(raw) {
		return "", false, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", true, err
	}
	return s, true, nil
}

func readOptionalBool(m map[string]json.RawMessage, key string) (bool, bool, error) {
	raw, exists := m[key]
	if !exists || isJSONNull(raw) {
		return false, false, nil
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err != nil {
		return false, true, err
	}
	return b, true, nil
}

func isJSONNull(raw json.RawMessage) bool {
	return len(raw) == 0 || strings.TrimSpace(string(raw)) == "null"
}
