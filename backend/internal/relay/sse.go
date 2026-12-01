package relay

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/nsxzhou/go-ai-mcp-gateway/internal/domain"
)

type sseConfig struct {
	Endpoint              string
	TranslatedToResponses bool
	LogicalModel          string
	RawRequestBody        []byte
	FirstByteTimeout      time.Duration
	IdleTimeout           time.Duration
	HeartbeatInterval     time.Duration
	DrainCh               <-chan struct{}
	StartedAt             time.Time
}

type sseOutcome struct {
	HTTPStatus      int
	TTFT            time.Duration
	TTFTMs          int32
	Usage           CanonicalUsage
	ErrorCode       string
	UpstreamFailure bool
}

type sseReadResult struct {
	ev  CanonicalStreamEvent
	err error
}

func streamUpstreamSSE(
	reqCtx context.Context,
	w http.ResponseWriter,
	upstreamResp *http.Response,
	cfg sseConfig,
) (sseOutcome, error) {
	outcome := sseOutcome{HTTPStatus: http.StatusOK}
	acc := acquireStreamAccumulator()
	defer releaseStreamAccumulator(acc)

	br := acquireBufioReader(upstreamResp.Body)
	upstreamCtx, cancelUpstream := context.WithCancel(reqCtx)
	ch := make(chan sseReadResult, 1)
	readerDone := make(chan struct{})

	go func() {
		defer close(readerDone)
		for {
			ev, err := parseNextSSEEvent(br)
			select {
			case ch <- sseReadResult{ev: ev, err: err}:
			case <-upstreamCtx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()

	defer func() {
		cancelUpstream()
		_ = upstreamResp.Body.Close()
		<-readerDone
		releaseBufioReader(br)
	}()

	var translator *responsesStreamTranslator
	if cfg.TranslatedToResponses {
		translator = newResponsesStreamTranslator(cfg.LogicalModel)
	}

	// Phase 1: wait for the first valid upstream SSE event BEFORE committing 200 headers.
	firstTimer := time.NewTimer(cfg.FirstByteTimeout)
	var firstEv CanonicalStreamEvent
	for {
		select {
		case <-cfg.DrainCh:
			firstTimer.Stop()
			return sseOutcome{HTTPStatus: http.StatusServiceUnavailable, ErrorCode: ErrCodeServerDraining},
				NewGatewayError(http.StatusServiceUnavailable, ErrTypeServer, ErrCodeServerDraining, "gateway is shutting down")
		case <-reqCtx.Done():
			firstTimer.Stop()
			return sseOutcome{HTTPStatus: 499, ErrorCode: "client_canceled"}, reqCtx.Err()
		case <-firstTimer.C:
			return sseOutcome{HTTPStatus: http.StatusGatewayTimeout, ErrorCode: ErrCodeUpstreamTimeout},
				NewGatewayError(http.StatusGatewayTimeout, ErrTypeUpstream, ErrCodeUpstreamTimeout, "upstream timed out before first SSE event")
		case res := <-ch:
			if res.err != nil {
				firstTimer.Stop()
				return sseOutcome{HTTPStatus: http.StatusBadGateway, ErrorCode: ErrCodeUpstreamError},
					NewGatewayError(http.StatusBadGateway, ErrTypeUpstream, ErrCodeUpstreamError, "upstream closed stream before first SSE event")
			}
			if strings.TrimSpace(res.ev.Data) == "" || strings.TrimSpace(res.ev.Data) == "[DONE]" {
				continue
			}
			firstEv = res.ev
			firstTimer.Stop()
			goto firstByteReady
		}
	}

firstByteReady:
	rc := http.NewResponseController(w)
	// Clear any residual write deadline before long-lived SSE streaming.
	_ = rc.SetWriteDeadline(time.Time{})

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	ttft := max(0, time.Since(cfg.StartedAt))
	outcome.TTFT = ttft
	outcome.TTFTMs = max(0, int32(ttft.Milliseconds()))

	seenTerminalEvent := false
	done, seenTerminal, upstreamErr, writeErr := emitStreamEvent(w, rc, cfg, acc, translator, firstEv)
	if seenTerminal {
		seenTerminalEvent = true
	}
	if upstreamErr != "" {
		outcome.Usage = acc.FinalizeUsage(cfg.RawRequestBody)
		outcome.ErrorCode = upstreamErr
		outcome.UpstreamFailure = true
		return outcome, nil
	}
	if writeErr != nil {
		outcome.Usage = acc.FinalizeUsage(cfg.RawRequestBody)
		outcome.ErrorCode = "client_write_error"
		return outcome, nil
	}
	if done {
		outcome.Usage = acc.FinalizeUsage(cfg.RawRequestBody)
		return outcome, nil
	}

	// Phase 2: post-first-byte streaming with idle timeout, 15s keepalive ping, and drainCh handling.
	idleTimer := time.NewTimer(cfg.IdleTimeout)
	defer idleTimer.Stop()
	hbTicker := time.NewTicker(cfg.HeartbeatInterval)
	defer hbTicker.Stop()

	for {
		select {
		case <-cfg.DrainCh:
			emitInBandError(w, rc, cfg, translator, ErrTypeServer, ErrCodeServerDraining, "gateway is shutting down")
			outcome.Usage = acc.FinalizeUsage(cfg.RawRequestBody)
			outcome.ErrorCode = ErrCodeServerDraining
			return outcome, nil
		case <-reqCtx.Done():
			outcome.Usage = acc.FinalizeUsage(cfg.RawRequestBody)
			outcome.ErrorCode = "client_canceled"
			return outcome, nil
		case <-idleTimer.C:
			emitInBandError(w, rc, cfg, translator, ErrTypeUpstream, ErrCodeUpstreamTimeout, "upstream SSE stream idle timeout")
			outcome.Usage = acc.FinalizeUsage(cfg.RawRequestBody)
			outcome.ErrorCode = ErrCodeUpstreamTimeout
			outcome.UpstreamFailure = true
			return outcome, nil
		case <-hbTicker.C:
			if _, err := io.WriteString(w, ": ping\n\n"); err != nil {
				outcome.Usage = acc.FinalizeUsage(cfg.RawRequestBody)
				outcome.ErrorCode = "client_write_error"
				return outcome, nil
			}
			if err := rc.Flush(); err != nil {
				outcome.Usage = acc.FinalizeUsage(cfg.RawRequestBody)
				outcome.ErrorCode = "client_write_error"
				return outcome, nil
			}
		case res := <-ch:
			if !idleTimer.Stop() {
				select {
				case <-idleTimer.C:
				default:
				}
			}
			idleTimer.Reset(cfg.IdleTimeout)

			if res.err != nil {
				if errors.Is(res.err, io.EOF) && seenTerminalEvent {
					outcome.Usage = acc.FinalizeUsage(cfg.RawRequestBody)
					return outcome, nil
				}
				emitInBandError(w, rc, cfg, translator, ErrTypeUpstream, ErrCodeUpstreamError, "upstream SSE stream interrupted")
				outcome.Usage = acc.FinalizeUsage(cfg.RawRequestBody)
				outcome.ErrorCode = ErrCodeUpstreamError
				outcome.UpstreamFailure = true
				return outcome, nil
			}

			done, seenTerminal, upstreamErr, err := emitStreamEvent(w, rc, cfg, acc, translator, res.ev)
			if seenTerminal {
				seenTerminalEvent = true
			}
			if upstreamErr != "" {
				outcome.Usage = acc.FinalizeUsage(cfg.RawRequestBody)
				outcome.ErrorCode = upstreamErr
				outcome.UpstreamFailure = true
				return outcome, nil
			}
			if err != nil {
				outcome.Usage = acc.FinalizeUsage(cfg.RawRequestBody)
				outcome.ErrorCode = "client_write_error"
				return outcome, nil
			}
			if done {
				outcome.Usage = acc.FinalizeUsage(cfg.RawRequestBody)
				return outcome, nil
			}
		}
	}
}

func emitStreamEvent(
	w http.ResponseWriter,
	rc *http.ResponseController,
	cfg sseConfig,
	acc *streamAccumulator,
	translator *responsesStreamTranslator,
	ev CanonicalStreamEvent,
) (done bool, seenTerminal bool, upstreamErr string, err error) {
	trimmedData := strings.TrimSpace(ev.Data)
	if trimmedData == "" {
		return false, false, "", nil
	}

	if cfg.TranslatedToResponses {
		if trimmedData == "[DONE]" {
			finalUsage := acc.FinalizeUsage(cfg.RawRequestBody)
			for _, outEv := range translator.Finish(finalUsage) {
				if err := writeSSEFrame(w, outEv); err != nil {
					return false, false, "", err
				}
			}
			return true, true, "", rc.Flush()
		}
		acc.AppendChatChunk([]byte(trimmedData))
		outEvents, decErr := translator.FeedChatChunk([]byte(trimmedData))
		if decErr != nil {
			// Surface upstream JSON error payload or abort via Responses error frames.
			for _, errEv := range translator.Fail(ErrTypeUpstream, ErrCodeUpstreamError, "invalid upstream SSE chunk") {
				_ = writeSSEFrame(w, errEv)
			}
			_ = rc.Flush()
			return true, true, ErrCodeUpstreamError, nil
		}
		for _, outEv := range outEvents {
			if err := writeSSEFrame(w, outEv); err != nil {
				return false, false, "", err
			}
		}
		if len(outEvents) > 0 {
			if err := rc.Flush(); err != nil {
				return false, false, "", err
			}
		}
		return false, false, "", nil
	}

	// Same-protocol passthrough (Chat Completions or native Responses).
	if cfg.Endpoint == domain.EndpointChatCompletions {
		if trimmedData == "[DONE]" {
			if err := writeSSEFrame(w, CanonicalStreamEvent{Data: "[DONE]"}); err != nil {
				return false, false, "", err
			}
			return true, true, "", rc.Flush()
		}
		acc.AppendChatChunk([]byte(trimmedData))
		if err := writeSSEFrame(w, ev); err != nil {
			return false, false, "", err
		}
		return false, false, "", rc.Flush()
	}

	// Native Responses passthrough.
	acc.AppendResponsesEvent([]byte(trimmedData))
	if err := writeSSEFrame(w, ev); err != nil {
		return false, false, "", err
	}
	if err := rc.Flush(); err != nil {
		return false, false, "", err
	}
	evType := detectResponsesEventType(ev, trimmedData)
	if isTerminalResponsesEvent(evType) {
		return true, true, "", nil
	}
	// Preserve error->response.failed sequence if upstream emits both, while avoiding duplicate in-band errors on immediate EOF.
	return false, evType == "error", "", nil
}

func detectResponsesEventType(ev CanonicalStreamEvent, trimmedData string) string {
	if name := strings.TrimSpace(ev.Event); name != "" && name != "message" {
		return name
	}
	var envelope struct {
		Type string `json:"type"`
	}
	if json.Unmarshal([]byte(trimmedData), &envelope) == nil {
		return strings.TrimSpace(envelope.Type)
	}
	return ""
}

func isTerminalResponsesEvent(evType string) bool {
	return evType == "response.completed" || evType == "response.failed" || evType == "response.incomplete"
}

func emitInBandError(
	w http.ResponseWriter,
	rc *http.ResponseController,
	cfg sseConfig,
	translator *responsesStreamTranslator,
	errType, errCode, message string,
) {
	if cfg.Endpoint == domain.EndpointResponses {
		if translator != nil {
			for _, ev := range translator.Fail(errType, errCode, message) {
				_ = writeSSEFrame(w, ev)
			}
		} else {
			errPayload, _ := json.Marshal(map[string]any{
				"type":    "error",
				"code":    errCode,
				"message": message,
				"param":   nil,
			})
			_ = writeSSEFrame(w, CanonicalStreamEvent{Event: "error", Data: string(errPayload)})
			failPayload, _ := json.Marshal(map[string]any{
				"type": "response.failed",
				"response": map[string]any{
					"status": "failed",
					"error": map[string]any{
						"type":    errType,
						"code":    errCode,
						"message": message,
					},
				},
			})
			_ = writeSSEFrame(w, CanonicalStreamEvent{Event: "response.failed", Data: string(failPayload)})
		}
		_ = rc.Flush()
		return
	}

	// Chat Completions in-band error + [DONE].
	errJSON, _ := json.Marshal(NewOpenAIErrorEnvelope(errType, errCode, "", message))
	_ = writeSSEFrame(w, CanonicalStreamEvent{Data: string(errJSON)})
	_ = writeSSEFrame(w, CanonicalStreamEvent{Data: "[DONE]"})
	_ = rc.Flush()
}

func writeSSEFrame(w io.Writer, ev CanonicalStreamEvent) error {
	buf := acquireBuffer()
	defer releaseBuffer(buf)

	if ev.Event != "" {
		buf.WriteString("event: ")
		buf.WriteString(ev.Event)
		buf.WriteByte('\n')
	}
	if ev.Data != "" {
		for line := range strings.SplitSeq(ev.Data, "\n") {
			buf.WriteString("data: ")
			buf.WriteString(line)
			buf.WriteByte('\n')
		}
	}
	buf.WriteByte('\n')
	_, err := w.Write(buf.Bytes())
	return err
}

func parseNextSSEEvent(br *bufio.Reader) (CanonicalStreamEvent, error) {
	var eventName string
	var dataLines []string

	for {
		line, err := br.ReadString('\n')
		trimmed := strings.TrimRight(line, "\r\n")

		if trimmed == "" {
			if len(dataLines) > 0 || eventName != "" {
				return CanonicalStreamEvent{
					Event: eventName,
					Data:  strings.Join(dataLines, "\n"),
				}, nil
			}
			if err != nil {
				return CanonicalStreamEvent{}, err
			}
			continue
		}

		if strings.HasPrefix(trimmed, ":") {
			// Skip SSE comment/keepalive lines.
			if err != nil {
				if len(dataLines) > 0 || eventName != "" {
					return CanonicalStreamEvent{Event: eventName, Data: strings.Join(dataLines, "\n")}, nil
				}
				return CanonicalStreamEvent{}, err
			}
			continue
		}

		if val, ok := strings.CutPrefix(trimmed, "event:"); ok {
			eventName = strings.TrimSpace(val)
		} else if val, ok := strings.CutPrefix(trimmed, "data:"); ok {
			dataLines = append(dataLines, strings.TrimPrefix(val, " "))
		}

		if err != nil {
			if len(dataLines) > 0 || eventName != "" {
				return CanonicalStreamEvent{
					Event: eventName,
					Data:  strings.Join(dataLines, "\n"),
				}, nil
			}
			return CanonicalStreamEvent{}, err
		}
	}
}

func fmtUpstreamBadStatus(status int, body []byte) *GatewayError {
	// If upstream returned a valid OpenAI-style error envelope, surface message cleanly without leaking secrets.
	var parsed OpenAIErrorEnvelope
	if json.Unmarshal(body, &parsed) == nil && parsed.Error.Message != "" {
		errType := parsed.Error.Type
		if errType == "" {
			errType = ErrTypeUpstream
		}
		code := ""
		if parsed.Error.Code != nil {
			code = *parsed.Error.Code
		}
		return NewGatewayError(status, errType, code, parsed.Error.Message)
	}
	return NewGatewayError(status, ErrTypeUpstream, ErrCodeUpstreamError, fmt.Sprintf("upstream returned status %d", status))
}
