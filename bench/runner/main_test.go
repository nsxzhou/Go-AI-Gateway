package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPercentileAndCSV(t *testing.T) {
	vals := []float64{10, 2, 5, 1, 8, 3, 9, 4, 6, 7}
	if got := percentile(vals, 0.50); got != 5 {
		t.Fatalf("p50 = %.2f, want 5", got)
	}
	if got := percentile(vals, 0.95); got != 10 {
		t.Fatalf("p95 = %.2f, want 10", got)
	}
	if got := percentile(nil, 0.99); got != 0 {
		t.Fatalf("empty p99 = %.2f, want 0", got)
	}

	levels, err := parseConcurrencyCSV("200, 500,1000")
	if err != nil || len(levels) != 3 || levels[0] != 200 || levels[2] != 1000 {
		t.Fatalf("unexpected parseConcurrencyCSV: %v err=%v", levels, err)
	}
	if _, err := parseConcurrencyCSV("0"); err == nil {
		t.Fatal("expected error for 0 concurrency")
	}
}

func TestExecuteOneSSESkipsCommentsAndMeasuresTTFT(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)
		_, _ = w.Write([]byte(": ping\n\n"))
		flusher.Flush()
		time.Sleep(35 * time.Millisecond)
		_, _ = w.Write([]byte("data: {\"id\":\"1\",\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n"))
		flusher.Flush()
		_, _ = w.Write([]byte("data: [DONE]\n\n"))
		flusher.Flush()
	}))
	defer srv.Close()

	ttft, err := executeOneSSE(newBenchHTTPClient(), srv.URL, "gw-vk-test", []byte(`{"stream":true}`))
	if err != nil {
		t.Fatalf("executeOneSSE failed: %v", err)
	}
	if ttft < 30*time.Millisecond {
		t.Fatalf("expected TTFT >= 30ms (ignoring : ping), got %v", ttft)
	}
	if !strings.Contains(srv.URL, "http://") {
		t.Fatal("unexpected URL")
	}
}
