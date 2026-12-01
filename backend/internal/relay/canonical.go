package relay

import "encoding/json"

// CanonicalRequest represents the normalized internal model used when translating
// stateless Responses API payloads to Chat Completions upstreams.
type CanonicalRequest struct {
	Model             string               `json:"model"`
	Messages          []CanonicalMessage   `json:"messages"`
	Tools             []CanonicalTool      `json:"tools,omitempty"`
	ToolChoice        any                  `json:"tool_choice,omitempty"`
	ResponseFormat    *CanonicalTextFormat `json:"response_format,omitempty"`
	MaxTokens         *int32               `json:"max_tokens,omitempty"`
	Temperature       *float64             `json:"temperature,omitempty"`
	TopP              *float64             `json:"top_p,omitempty"`
	Stop              any                  `json:"stop,omitempty"`
	ParallelToolCalls *bool                `json:"parallel_tool_calls,omitempty"`
	User              string               `json:"user,omitempty"`
	Stream            bool                 `json:"stream"`
	StreamOptions     *StreamOptions       `json:"stream_options,omitempty"`
}

// StreamOptions configures streaming usage reporting on Chat Completions upstreams.
type StreamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

// CanonicalMessage represents one message in a Chat Completions conversation turn.
type CanonicalMessage struct {
	Role       string              `json:"role"`
	Content    any                 `json:"content,omitempty"`
	ToolCalls  []CanonicalToolCall `json:"tool_calls,omitempty"`
	ToolCallID string              `json:"tool_call_id,omitempty"`
}

// CanonicalToolCall represents a function call emitted by the assistant or replayed in history.
type CanonicalToolCall struct {
	Index    *int                  `json:"index,omitempty"`
	ID       string                `json:"id"`
	Type     string                `json:"type"`
	Function CanonicalFunctionCall `json:"function"`
}

// CanonicalFunctionCall holds function tool call name and serialized JSON arguments.
type CanonicalFunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// CanonicalTool represents a Chat Completions function tool declaration.
type CanonicalTool struct {
	Type     string                `json:"type"`
	Function CanonicalFunctionSpec `json:"function"`
}

// CanonicalFunctionSpec describes the callable schema of a function tool.
type CanonicalFunctionSpec struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
	Strict      *bool           `json:"strict,omitempty"`
}

// CanonicalTextFormat maps Responses API text.format to Chat Completions response_format.
type CanonicalTextFormat struct {
	Type       string               `json:"type"`
	JSONSchema *CanonicalJSONSchema `json:"json_schema,omitempty"`
}

// CanonicalJSONSchema defines a structured JSON schema constraint.
type CanonicalJSONSchema struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Schema      json.RawMessage `json:"schema,omitempty"`
	Strict      *bool           `json:"strict,omitempty"`
}

// CanonicalUsage tracks normalized input/output/total tokens and estimation status.
type CanonicalUsage struct {
	InputTokens  int32
	OutputTokens int32
	TotalTokens  int32
	Estimated    bool
}

// CanonicalStreamEvent is a unified internal SSE frame emitted by upstream readers or translators.
type CanonicalStreamEvent struct {
	Event string
	Data  string
}
