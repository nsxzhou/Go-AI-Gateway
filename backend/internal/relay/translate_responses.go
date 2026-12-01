package relay

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

type chatCompletionResponse struct {
	ID      string `json:"id"`
	Created int64  `json:"created"`
	Model   string `json:"model"`
	Choices []struct {
		Index   int `json:"index"`
		Message struct {
			Role      string `json:"role"`
			Content   string `json:"content"`
			ToolCalls []struct {
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
}

type chatCompletionChunk struct {
	ID      string `json:"id"`
	Created int64  `json:"created"`
	Model   string `json:"model"`
	Choices []struct {
		Index int `json:"index"`
		Delta struct {
			Role      string `json:"role"`
			Content   string `json:"content"`
			ToolCalls []struct {
				Index    *int   `json:"index"`
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
}

// TranslateChatResponseToResponses converts a non-streaming Chat Completions JSON response
// into an OpenAI Responses API JSON object.
func TranslateChatResponseToResponses(chatBody []byte, logicalModel string, rawReqBody []byte) ([]byte, CanonicalUsage, error) {
	var resp chatCompletionResponse
	if err := json.Unmarshal(chatBody, &resp); err != nil {
		return nil, CanonicalUsage{}, fmt.Errorf("decode chat completions response: %w", err)
	}

	respID := "resp_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	createdAt := resp.Created
	if createdAt == 0 {
		createdAt = time.Now().Unix()
	}
	modelName := logicalModel
	if modelName == "" {
		modelName = resp.Model
	}

	output := make([]map[string]any, 0, 2)
	var textForEst strings.Builder
	status := "completed"
	var incompleteDetails any

	if len(resp.Choices) > 0 {
		choice := resp.Choices[0]
		if choice.FinishReason == "length" {
			status = "incomplete"
			incompleteDetails = map[string]string{"reason": "max_output_tokens"}
		}

		if choice.Message.Content != "" || len(choice.Message.ToolCalls) == 0 {
			textForEst.WriteString(choice.Message.Content)
			output = append(output, map[string]any{
				"id":     "msg_" + strings.ReplaceAll(uuid.NewString(), "-", ""),
				"type":   "message",
				"status": "completed",
				"role":   "assistant",
				"content": []map[string]any{
					{
						"type":        "output_text",
						"text":        choice.Message.Content,
						"annotations": []any{},
					},
				},
			})
		}

		for _, tc := range choice.Message.ToolCalls {
			textForEst.WriteString(tc.Function.Name)
			textForEst.WriteString(tc.Function.Arguments)
			output = append(output, map[string]any{
				"id":        "fc_" + strings.ReplaceAll(uuid.NewString(), "-", ""),
				"type":      "function_call",
				"status":    "completed",
				"call_id":   tc.ID,
				"name":      tc.Function.Name,
				"arguments": tc.Function.Arguments,
			})
		}
	}

	usage, ok := extractUsageFromChatPayload(chatBody)
	if !ok {
		inTok := EstimateInputTokensFromJSON(rawReqBody)
		outTok := EstimateTextTokens(textForEst.String())
		usage = CanonicalUsage{
			InputTokens:  inTok,
			OutputTokens: outTok,
			TotalTokens:  inTok + outTok,
			Estimated:    true,
		}
	}

	payload := map[string]any{
		"id":         respID,
		"object":     "response",
		"created_at": createdAt,
		"status":     status,
		"model":      modelName,
		"output":     output,
		"usage": map[string]any{
			"input_tokens":  usage.InputTokens,
			"output_tokens": usage.OutputTokens,
			"total_tokens":  usage.TotalTokens,
		},
	}
	if incompleteDetails != nil {
		payload["incomplete_details"] = incompleteDetails
	}

	encoded, err := json.Marshal(payload)
	return encoded, usage, err
}

type translatedToolCall struct {
	itemID      string
	callID      string
	name        string
	outputIndex int
	args        strings.Builder
	closed      bool
}

// responsesStreamTranslator maintains ordered state for translating Chat Completions SSE chunks
// into OpenAI Responses API semantic SSE events.
type responsesStreamTranslator struct {
	responseID    string
	model         string
	createdAt     int64
	seq           int
	started       bool
	nextOutputIdx int

	messageOpen   bool
	messageClosed bool
	messageItemID string
	messageOutIdx int
	messageText   strings.Builder

	toolCalls   []*translatedToolCall
	toolByIndex map[int]*translatedToolCall

	finishReason string
	usage        CanonicalUsage
	hasUsage     bool
	finished     bool
}

func newResponsesStreamTranslator(logicalModel string) *responsesStreamTranslator {
	return &responsesStreamTranslator{
		responseID:  "resp_" + strings.ReplaceAll(uuid.NewString(), "-", ""),
		model:       logicalModel,
		createdAt:   time.Now().Unix(),
		toolByIndex: make(map[int]*translatedToolCall),
	}
}

func (t *responsesStreamTranslator) nextSeq() int {
	s := t.seq
	t.seq++
	return s
}

func (t *responsesStreamTranslator) makeEvent(eventType string, body map[string]any) CanonicalStreamEvent {
	body["type"] = eventType
	body["sequence_number"] = t.nextSeq()
	raw, _ := json.Marshal(body)
	return CanonicalStreamEvent{
		Event: eventType,
		Data:  string(raw),
	}
}

func (t *responsesStreamTranslator) ensureStarted() []CanonicalStreamEvent {
	if t.started {
		return nil
	}
	t.started = true
	baseResp := func() map[string]any {
		return map[string]any{
			"id":         t.responseID,
			"object":     "response",
			"created_at": t.createdAt,
			"status":     "in_progress",
			"model":      t.model,
			"output":     []any{},
		}
	}
	return []CanonicalStreamEvent{
		t.makeEvent("response.created", map[string]any{"response": baseResp()}),
		t.makeEvent("response.in_progress", map[string]any{"response": baseResp()}),
	}
}

func (t *responsesStreamTranslator) ensureMessageOpen() []CanonicalStreamEvent {
	if t.messageOpen {
		return nil
	}
	t.messageOpen = true
	t.messageItemID = "msg_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	t.messageOutIdx = t.nextOutputIdx
	t.nextOutputIdx++

	return []CanonicalStreamEvent{
		t.makeEvent("response.output_item.added", map[string]any{
			"output_index": t.messageOutIdx,
			"item": map[string]any{
				"id":      t.messageItemID,
				"type":    "message",
				"status":  "in_progress",
				"role":    "assistant",
				"content": []any{},
			},
		}),
		t.makeEvent("response.content_part.added", map[string]any{
			"item_id":       t.messageItemID,
			"output_index":  t.messageOutIdx,
			"content_index": 0,
			"part": map[string]any{
				"type":        "output_text",
				"text":        "",
				"annotations": []any{},
			},
		}),
	}
}

func (t *responsesStreamTranslator) closeMessageIfOpen() []CanonicalStreamEvent {
	if !t.messageOpen || t.messageClosed {
		return nil
	}
	t.messageClosed = true
	fullText := t.messageText.String()
	part := map[string]any{
		"type":        "output_text",
		"text":        fullText,
		"annotations": []any{},
	}
	return []CanonicalStreamEvent{
		t.makeEvent("response.output_text.done", map[string]any{
			"item_id":       t.messageItemID,
			"output_index":  t.messageOutIdx,
			"content_index": 0,
			"text":          fullText,
		}),
		t.makeEvent("response.content_part.done", map[string]any{
			"item_id":       t.messageItemID,
			"output_index":  t.messageOutIdx,
			"content_index": 0,
			"part":          part,
		}),
		t.makeEvent("response.output_item.done", map[string]any{
			"output_index": t.messageOutIdx,
			"item": map[string]any{
				"id":      t.messageItemID,
				"type":    "message",
				"status":  "completed",
				"role":    "assistant",
				"content": []any{part},
			},
		}),
	}
}

func (t *responsesStreamTranslator) FeedChatChunk(rawJSON []byte) ([]CanonicalStreamEvent, error) {
	if u, ok := extractUsageFromChatPayload(rawJSON); ok {
		t.usage = u
		t.hasUsage = true
	}

	var chunk chatCompletionChunk
	if err := json.Unmarshal(rawJSON, &chunk); err != nil {
		return nil, err
	}
	if chunk.Created > 0 && !t.started {
		t.createdAt = chunk.Created
	}
	if t.model == "" && chunk.Model != "" {
		t.model = chunk.Model
	}

	var events []CanonicalStreamEvent
	events = append(events, t.ensureStarted()...)

	if len(chunk.Choices) == 0 {
		return events, nil
	}
	choice := chunk.Choices[0]
	if choice.FinishReason != nil && *choice.FinishReason != "" {
		t.finishReason = *choice.FinishReason
	}

	if choice.Delta.Content != "" {
		events = append(events, t.ensureMessageOpen()...)
		t.messageText.WriteString(choice.Delta.Content)
		events = append(events, t.makeEvent("response.output_text.delta", map[string]any{
			"item_id":       t.messageItemID,
			"output_index":  t.messageOutIdx,
			"content_index": 0,
			"delta":         choice.Delta.Content,
		}))
	}

	for _, tcDelta := range choice.Delta.ToolCalls {
		events = append(events, t.closeMessageIfOpen()...)
		idx := 0
		if tcDelta.Index != nil {
			idx = *tcDelta.Index
		}
		tc, exists := t.toolByIndex[idx]
		if !exists {
			callID := tcDelta.ID
			if callID == "" {
				callID = "call_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
			}
			tc = &translatedToolCall{
				itemID:      "fc_" + strings.ReplaceAll(uuid.NewString(), "-", ""),
				callID:      callID,
				name:        tcDelta.Function.Name,
				outputIndex: t.nextOutputIdx,
			}
			t.nextOutputIdx++
			t.toolByIndex[idx] = tc
			t.toolCalls = append(t.toolCalls, tc)

			events = append(events, t.makeEvent("response.output_item.added", map[string]any{
				"output_index": tc.outputIndex,
				"item": map[string]any{
					"id":        tc.itemID,
					"type":      "function_call",
					"status":    "in_progress",
					"call_id":   tc.callID,
					"name":      tc.name,
					"arguments": "",
				},
			}))
		} else {
			if tc.name == "" && tcDelta.Function.Name != "" {
				tc.name = tcDelta.Function.Name
			}
			if tcDelta.ID != "" {
				tc.callID = tcDelta.ID
			}
		}

		if tcDelta.Function.Arguments != "" {
			tc.args.WriteString(tcDelta.Function.Arguments)
			events = append(events, t.makeEvent("response.function_call_arguments.delta", map[string]any{
				"item_id":      tc.itemID,
				"output_index": tc.outputIndex,
				"delta":        tcDelta.Function.Arguments,
			}))
		}
	}

	return events, nil
}

func (t *responsesStreamTranslator) Finish(finalUsage CanonicalUsage) []CanonicalStreamEvent {
	if t.finished {
		return nil
	}
	t.finished = true

	var events []CanonicalStreamEvent
	events = append(events, t.ensureStarted()...)
	events = append(events, t.closeMessageIfOpen()...)

	outputItems := make([]map[string]any, 0, 1+len(t.toolCalls))
	if t.messageOpen {
		outputItems = append(outputItems, map[string]any{
			"id":     t.messageItemID,
			"type":   "message",
			"status": "completed",
			"role":   "assistant",
			"content": []map[string]any{
				{
					"type":        "output_text",
					"text":        t.messageText.String(),
					"annotations": []any{},
				},
			},
		})
	}

	for _, tc := range t.toolCalls {
		args := tc.args.String()
		if !tc.closed {
			tc.closed = true
			events = append(events, t.makeEvent("response.function_call_arguments.done", map[string]any{
				"item_id":      tc.itemID,
				"output_index": tc.outputIndex,
				"arguments":    args,
			}))
			events = append(events, t.makeEvent("response.output_item.done", map[string]any{
				"output_index": tc.outputIndex,
				"item": map[string]any{
					"id":        tc.itemID,
					"type":      "function_call",
					"status":    "completed",
					"call_id":   tc.callID,
					"name":      tc.name,
					"arguments": args,
				},
			}))
		}
		outputItems = append(outputItems, map[string]any{
			"id":        tc.itemID,
			"type":      "function_call",
			"status":    "completed",
			"call_id":   tc.callID,
			"name":      tc.name,
			"arguments": args,
		})
	}

	status := "completed"
	eventName := "response.completed"
	var incompleteDetails any
	if t.finishReason == "length" {
		status = "incomplete"
		eventName = "response.incomplete"
		incompleteDetails = map[string]string{"reason": "max_output_tokens"}
	}

	respBody := map[string]any{
		"id":         t.responseID,
		"object":     "response",
		"created_at": t.createdAt,
		"status":     status,
		"model":      t.model,
		"output":     outputItems,
		"usage": map[string]any{
			"input_tokens":  finalUsage.InputTokens,
			"output_tokens": finalUsage.OutputTokens,
			"total_tokens":  finalUsage.TotalTokens,
		},
	}
	if incompleteDetails != nil {
		respBody["incomplete_details"] = incompleteDetails
	}

	events = append(events, t.makeEvent(eventName, map[string]any{
		"response": respBody,
	}))
	return events
}

func (t *responsesStreamTranslator) Fail(errType, errCode, message string) []CanonicalStreamEvent {
	if t.finished {
		return nil
	}
	t.finished = true
	var events []CanonicalStreamEvent
	events = append(events, t.makeEvent("error", map[string]any{
		"code":    errCode,
		"message": message,
		"param":   nil,
	}))
	events = append(events, t.makeEvent("response.failed", map[string]any{
		"response": map[string]any{
			"id":         t.responseID,
			"object":     "response",
			"created_at": t.createdAt,
			"status":     "failed",
			"model":      t.model,
			"error": map[string]any{
				"type":    errType,
				"code":    errCode,
				"message": message,
			},
		},
	}))
	return events
}
