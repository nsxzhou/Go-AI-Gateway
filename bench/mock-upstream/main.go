package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type mockConfig struct {
	ListenAddr    string
	TTFT          time.Duration
	ChunkInterval time.Duration
	Chunks        int
}

func loadMockConfig() mockConfig {
	cfg := mockConfig{
		ListenAddr:    envOrDefault("MOCK_LISTEN_ADDR", ":8090"),
		TTFT:          envDurationOrDefault("MOCK_TTFT", 500*time.Millisecond),
		ChunkInterval: envDurationOrDefault("MOCK_CHUNK_INTERVAL", 20*time.Millisecond),
		Chunks:        envIntOrDefault("MOCK_CHUNKS", 20),
	}
	flag.StringVar(&cfg.ListenAddr, "listen", cfg.ListenAddr, "listen address")
	flag.DurationVar(&cfg.TTFT, "ttft", cfg.TTFT, "deterministic time-to-first-token delay")
	flag.DurationVar(&cfg.ChunkInterval, "chunk-interval", cfg.ChunkInterval, "inter-chunk streaming interval")
	flag.IntVar(&cfg.Chunks, "chunks", cfg.Chunks, "number of content chunks emitted per response")
	flag.Parse()
	if cfg.Chunks < 1 {
		cfg.Chunks = 1
	}
	return cfg
}

func main() {
	cfg := loadMockConfig()
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           newMockHandler(cfg),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("mock-upstream listening",
			slog.String("addr", cfg.ListenAddr),
			slog.Duration("ttft", cfg.TTFT),
			slog.Duration("chunk_interval", cfg.ChunkInterval),
			slog.Int("chunks", cfg.Chunks),
		)
		errCh <- srv.ListenAndServe()
	}()

	sigCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("mock-upstream server error", slog.String("error", err.Error()))
			os.Exit(1)
		}
	case <-sigCtx.Done():
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}
}

func newMockHandler(cfg mockConfig) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		handleChatCompletions(w, r, cfg)
	})
	mux.HandleFunc("POST /v1/responses", func(w http.ResponseWriter, r *http.Request) {
		handleResponses(w, r, cfg)
	})
	return mux
}

type chatReq struct {
	Model         string `json:"model"`
	Stream        bool   `json:"stream"`
	StreamOptions *struct {
		IncludeUsage bool `json:"include_usage"`
	} `json:"stream_options"`
}

type responsesReq struct {
	Model  string `json:"model"`
	Stream bool   `json:"stream"`
}

func handleChatCompletions(w http.ResponseWriter, r *http.Request, cfg mockConfig) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	var req chatReq
	if err := json.Unmarshal(body, &req); err != nil || strings.TrimSpace(req.Model) == "" {
		http.Error(w, `{"error":{"message":"invalid chat request"}}`, http.StatusBadRequest)
		return
	}

	if !sleepContext(r.Context(), cfg.TTFT) {
		return
	}

	inputTokens := max(1, (len(body)+3)/4)
	outputTokens := cfg.Chunks
	totalTokens := inputTokens + outputTokens

	if !req.Stream {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":      "chatcmpl-mock",
			"object":  "chat.completion",
			"created": time.Now().Unix(),
			"model":   req.Model,
			"choices": []map[string]any{
				{
					"index": 0,
					"message": map[string]any{
						"role":    "assistant",
						"content": strings.Repeat("tok ", cfg.Chunks),
					},
					"finish_reason": "stop",
				},
			},
			"usage": map[string]any{
				"prompt_tokens":     inputTokens,
				"completion_tokens": outputTokens,
				"total_tokens":      totalTokens,
			},
		})
		return
	}

	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)

	created := time.Now().Unix()
	for i := 0; i < cfg.Chunks; i++ {
		if i > 0 && !sleepContext(r.Context(), cfg.ChunkInterval) {
			return
		}
		chunk := map[string]any{
			"id":      "chatcmpl-mock",
			"object":  "chat.completion.chunk",
			"created": created,
			"model":   req.Model,
			"choices": []map[string]any{
				{
					"index": 0,
					"delta": map[string]any{
						"content": fmt.Sprintf("w%d ", i),
					},
				},
			},
		}
		if i == cfg.Chunks-1 {
			chunk["choices"].([]map[string]any)[0]["finish_reason"] = "stop"
		}
		if err := writeSSE(w, "", chunk); err != nil {
			return
		}
		if err := rc.Flush(); err != nil {
			return
		}
	}

	if req.StreamOptions != nil && req.StreamOptions.IncludeUsage {
		usageChunk := map[string]any{
			"id":      "chatcmpl-mock",
			"object":  "chat.completion.chunk",
			"created": created,
			"model":   req.Model,
			"choices": []any{},
			"usage": map[string]any{
				"prompt_tokens":     inputTokens,
				"completion_tokens": outputTokens,
				"total_tokens":      totalTokens,
			},
		}
		if err := writeSSE(w, "", usageChunk); err != nil {
			return
		}
	}
	_, _ = io.WriteString(w, "data: [DONE]\n\n")
	_ = rc.Flush()
}

func handleResponses(w http.ResponseWriter, r *http.Request, cfg mockConfig) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	var req responsesReq
	if err := json.Unmarshal(body, &req); err != nil || strings.TrimSpace(req.Model) == "" {
		http.Error(w, `{"error":{"message":"invalid responses request"}}`, http.StatusBadRequest)
		return
	}

	if !sleepContext(r.Context(), cfg.TTFT) {
		return
	}

	inputTokens := max(1, (len(body)+3)/4)
	outputTokens := cfg.Chunks
	totalTokens := inputTokens + outputTokens

	if !req.Stream {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":     "resp_mock",
			"object": "response",
			"status": "completed",
			"model":  req.Model,
			"output": []map[string]any{
				{
					"type": "message",
					"role": "assistant",
					"content": []map[string]any{
						{"type": "output_text", "text": strings.Repeat("tok ", cfg.Chunks)},
					},
				},
			},
			"usage": map[string]any{
				"input_tokens":  inputTokens,
				"output_tokens": outputTokens,
				"total_tokens":  totalTokens,
			},
		})
		return
	}

	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)

	if err := writeSSE(w, "response.created", map[string]any{
		"type": "response.created",
		"response": map[string]any{
			"id":     "resp_mock",
			"object": "response",
			"status": "in_progress",
			"model":  req.Model,
		},
	}); err != nil {
		return
	}
	if err := rc.Flush(); err != nil {
		return
	}

	for i := 0; i < cfg.Chunks; i++ {
		if i > 0 && !sleepContext(r.Context(), cfg.ChunkInterval) {
			return
		}
		if err := writeSSE(w, "response.output_text.delta", map[string]any{
			"type":         "response.output_text.delta",
			"output_index": 0,
			"delta":        fmt.Sprintf("w%d ", i),
		}); err != nil {
			return
		}
		if err := rc.Flush(); err != nil {
			return
		}
	}

	_ = writeSSE(w, "response.completed", map[string]any{
		"type": "response.completed",
		"response": map[string]any{
			"id":     "resp_mock",
			"object": "response",
			"status": "completed",
			"model":  req.Model,
			"usage": map[string]any{
				"input_tokens":  inputTokens,
				"output_tokens": outputTokens,
				"total_tokens":  totalTokens,
			},
		},
	})
	_ = rc.Flush()
}

func writeSSE(w io.Writer, eventName string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if eventName != "" {
		if _, err := fmt.Fprintf(w, "event: %s\n", eventName); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintf(w, "data: %s\n\n", raw)
	return err
}

func sleepContext(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

func envOrDefault(k, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		return v
	}
	return fallback
}

func envDurationOrDefault(k string, fallback time.Duration) time.Duration {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d >= 0 {
			return d
		}
	}
	return fallback
}

func envIntOrDefault(k string, fallback int) int {
	if v := strings.TrimSpace(os.Getenv(k)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return fallback
}
