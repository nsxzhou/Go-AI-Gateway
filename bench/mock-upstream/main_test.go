package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMockUpstreamChatAndResponsesSSE(t *testing.T) {
	cfg := mockConfig{
		TTFT:          40 * time.Millisecond,
		ChunkInterval: 2 * time.Millisecond,
		Chunks:        3,
	}
	srv := httptest.NewServer(newMockHandler(cfg))
	defer srv.Close()

	// 1. Chat Completions streaming with include_usage.
	started := time.Now()
	respChat, err := http.Post(srv.URL+"/v1/chat/completions", "application/json",
		strings.NewReader(`{"model":"gpt-4o","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatalf("chat post failed: %v", err)
	}
	defer respChat.Body.Close()
	ttft := time.Since(started)
	if ttft < 35*time.Millisecond {
		t.Fatalf("expected deterministic TTFT >= 35ms, got %v", ttft)
	}
	var buf strings.Builder
	tmp := make([]byte, 4096)
	for {
		n, rerr := respChat.Body.Read(tmp)
		if n > 0 {
			buf.Write(tmp[:n])
		}
		if rerr != nil {
			break
		}
	}
	chatBody := buf.String()
	if !strings.Contains(chatBody, `"completion_tokens":3`) || !strings.Contains(chatBody, "data: [DONE]") {
		t.Fatalf("unexpected chat SSE output:\n%s", chatBody)
	}

	// 2. Responses streaming.
	respResp, err := http.Post(srv.URL+"/v1/responses", "application/json",
		strings.NewReader(`{"model":"gpt-4o","stream":true,"input":"hi"}`))
	if err != nil {
		t.Fatalf("responses post failed: %v", err)
	}
	defer respResp.Body.Close()
	var buf2 strings.Builder
	for {
		n, rerr := respResp.Body.Read(tmp)
		if n > 0 {
			buf2.Write(tmp[:n])
		}
		if rerr != nil {
			break
		}
	}
	respBody := buf2.String()
	if !strings.Contains(respBody, "event: response.created") ||
		!strings.Contains(respBody, "event: response.output_text.delta") ||
		!strings.Contains(respBody, "event: response.completed") {
		t.Fatalf("unexpected responses SSE output:\n%s", respBody)
	}
}
