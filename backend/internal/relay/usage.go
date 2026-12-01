package relay

import (
	"encoding/json"
	"math"
	"strings"
)

// EstimateTextTokens computes a fast deterministic UTF-8 token estimate when upstream usage is missing.
// Uses ~4 bytes per token for ASCII and ~2 bytes per CJK/non-ASCII rune as a conservative ceiling.
func EstimateTextTokens(text string) int32 {
	if strings.TrimSpace(text) == "" {
		return 0
	}
	var units float64
	for _, r := range text {
		if r < 128 {
			units += 0.25
		} else {
			units += 0.55
		}
	}
	est := int32(math.Ceil(units))
	if est < 1 {
		return 1
	}
	return est
}

// EstimateInputTokensFromJSON approximates input tokens directly from raw JSON request bytes.
func EstimateInputTokensFromJSON(rawBody []byte) int32 {
	if len(rawBody) == 0 {
		return 0
	}
	est := int32((len(rawBody) + 3) / 4)
	if est < 1 {
		return 1
	}
	return est
}

// extractUsageFromChatPayload reads prompt/completion/total token fields from a Chat Completions JSON chunk or response.
func extractUsageFromChatPayload(raw []byte) (CanonicalUsage, bool) {
	var envelope struct {
		Usage *struct {
			PromptTokens     int32 `json:"prompt_tokens"`
			CompletionTokens int32 `json:"completion_tokens"`
			TotalTokens      int32 `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil || envelope.Usage == nil {
		return CanonicalUsage{}, false
	}
	u := CanonicalUsage{
		InputTokens:  max(0, envelope.Usage.PromptTokens),
		OutputTokens: max(0, envelope.Usage.CompletionTokens),
		TotalTokens:  max(0, envelope.Usage.TotalTokens),
	}
	if u.TotalTokens == 0 {
		u.TotalTokens = u.InputTokens + u.OutputTokens
	}
	return u, true
}

// extractUsageFromResponsesPayload reads input/output/total token fields from a Responses API JSON payload or event.
func extractUsageFromResponsesPayload(raw []byte) (CanonicalUsage, bool) {
	var envelope struct {
		Usage *struct {
			InputTokens  int32 `json:"input_tokens"`
			OutputTokens int32 `json:"output_tokens"`
			TotalTokens  int32 `json:"total_tokens"`
		} `json:"usage"`
		Response *struct {
			Usage *struct {
				InputTokens  int32 `json:"input_tokens"`
				OutputTokens int32 `json:"output_tokens"`
				TotalTokens  int32 `json:"total_tokens"`
			} `json:"usage"`
		} `json:"response"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return CanonicalUsage{}, false
	}
	src := envelope.Usage
	if src == nil && envelope.Response != nil {
		src = envelope.Response.Usage
	}
	if src == nil {
		return CanonicalUsage{}, false
	}
	u := CanonicalUsage{
		InputTokens:  max(0, src.InputTokens),
		OutputTokens: max(0, src.OutputTokens),
		TotalTokens:  max(0, src.TotalTokens),
	}
	if u.TotalTokens == 0 {
		u.TotalTokens = u.InputTokens + u.OutputTokens
	}
	return u, true
}
