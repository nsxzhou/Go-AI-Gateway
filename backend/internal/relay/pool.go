package relay

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"sync"
)

const (
	sseReaderBufSize   = 8 * 1024
	maxPooledBufferCap = 64 * 1024
)

var (
	bufioReaderPool = sync.Pool{
		New: func() any {
			return bufio.NewReaderSize(nil, sseReaderBufSize)
		},
	}

	bytesBufferPool = sync.Pool{
		New: func() any {
			return new(bytes.Buffer)
		},
	}

	streamAccumulatorPool = sync.Pool{
		New: func() any {
			return new(streamAccumulator)
		},
	}
)

func acquireBufioReader(r io.Reader) *bufio.Reader {
	br := bufioReaderPool.Get().(*bufio.Reader)
	br.Reset(r)
	return br
}

func releaseBufioReader(br *bufio.Reader) {
	if br == nil {
		return
	}
	br.Reset(nil)
	bufioReaderPool.Put(br)
}

func acquireBuffer() *bytes.Buffer {
	b := bytesBufferPool.Get().(*bytes.Buffer)
	b.Reset()
	return b
}

func releaseBuffer(b *bytes.Buffer) {
	if b == nil {
		return
	}
	// Drop oversized buffers instead of pinning multi-megabyte allocations in sync.Pool.
	if b.Cap() > maxPooledBufferCap {
		return
	}
	b.Reset()
	bytesBufferPool.Put(b)
}

type streamAccumulator struct {
	outputText strings.Builder
	usage      CanonicalUsage
	hasUsage   bool
}

func acquireStreamAccumulator() *streamAccumulator {
	acc := streamAccumulatorPool.Get().(*streamAccumulator)
	acc.Reset()
	return acc
}

func releaseStreamAccumulator(acc *streamAccumulator) {
	if acc == nil {
		return
	}
	acc.Reset()
	streamAccumulatorPool.Put(acc)
}

func (a *streamAccumulator) Reset() {
	a.outputText.Reset()
	a.usage = CanonicalUsage{}
	a.hasUsage = false
}

func (a *streamAccumulator) AppendChatChunk(raw []byte) {
	if u, ok := extractUsageFromChatPayload(raw); ok {
		a.usage = u
		a.hasUsage = true
	}
	var chunk struct {
		Choices []struct {
			Delta struct {
				Content   string `json:"content"`
				ToolCalls []struct {
					Function struct {
						Name      string `json:"name"`
						Arguments string `json:"arguments"`
					} `json:"function"`
				} `json:"tool_calls"`
			} `json:"delta"`
		} `json:"choices"`
	}
	if json.Unmarshal(raw, &chunk) != nil {
		return
	}
	for _, ch := range chunk.Choices {
		if ch.Delta.Content != "" {
			a.outputText.WriteString(ch.Delta.Content)
		}
		for _, tc := range ch.Delta.ToolCalls {
			a.outputText.WriteString(tc.Function.Name)
			a.outputText.WriteString(tc.Function.Arguments)
		}
	}
}

func (a *streamAccumulator) AppendResponsesEvent(raw []byte) {
	if u, ok := extractUsageFromResponsesPayload(raw); ok {
		a.usage = u
		a.hasUsage = true
	}
	var ev struct {
		Type  string `json:"type"`
		Delta string `json:"delta"`
	}
	if json.Unmarshal(raw, &ev) != nil {
		return
	}
	if ev.Delta != "" && (ev.Type == "response.output_text.delta" || ev.Type == "response.function_call_arguments.delta") {
		a.outputText.WriteString(ev.Delta)
	}
}

func (a *streamAccumulator) FinalizeUsage(rawRequestBody []byte) CanonicalUsage {
	if a.hasUsage {
		return a.usage
	}
	inTok := EstimateInputTokensFromJSON(rawRequestBody)
	outTok := EstimateTextTokens(a.outputText.String())
	return CanonicalUsage{
		InputTokens:  inTok,
		OutputTokens: outTok,
		TotalTokens:  inTok + outTok,
		Estimated:    true,
	}
}
