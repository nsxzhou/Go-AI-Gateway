package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func checkSnippet(t *testing.T, relPath, src string) []Violation {
	t.Helper()
	tmp := t.TempDir()
	full := filepath.Join(tmp, relPath)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(full, []byte(src), 0o600); err != nil {
		t.Fatalf("write snippet: %v", err)
	}
	vs, err := checkDir(filepath.Dir(full))
	if err != nil {
		t.Fatalf("checkDir failed: %v", err)
	}
	return vs
}

func assertHasRule(t *testing.T, vs []Violation, rule string) {
	t.Helper()
	for _, v := range vs {
		if v.Rule == rule {
			return
		}
	}
	t.Fatalf("expected violation for rule %q, got %+v", rule, vs)
}

func TestHTTPServerRules(t *testing.T) {
	badWriteTimeout := `package p
import (
	"context"
	"net"
	"net/http"
	"os/signal"
	"syscall"
	"time"
)
func start() {
	_ = &http.Server{
		WriteTimeout: 5 * time.Second,
		BaseContext: func(net.Listener) context.Context {
			ctx, _ := signal.NotifyContext(context.Background(), syscall.SIGTERM)
			return ctx
		},
	}
}`
	vs := checkSnippet(t, "cmd/gateway/bad.go", badWriteTimeout)
	assertHasRule(t, vs, "http-server-no-write-timeout")
	assertHasRule(t, vs, "http-server-no-signal-basecontext")
	assertHasRule(t, vs, "http-server-read-header-timeout")

	good := `package p
import (
	"context"
	"net"
	"net/http"
	"time"
)
func start(ch <-chan struct{}) {
	_ = &http.Server{
		ReadHeaderTimeout: 5 * time.Second,
		BaseContext: func(net.Listener) context.Context {
			return context.WithValue(context.Background(), struct{}{}, ch)
		},
	}
}`
	if vs := checkSnippet(t, "cmd/gateway/good.go", good); len(vs) != 0 {
		t.Fatalf("expected zero violations on good http.Server, got %+v", vs)
	}
}

func TestResponseWriterUnwrapRule(t *testing.T) {
	bad := `package server
import "net/http"
type badWriter struct{ http.ResponseWriter }
func (w *badWriter) Write(p []byte) (int, error) { return w.ResponseWriter.Write(p) }
`
	vs := checkSnippet(t, "internal/server/bad.go", bad)
	assertHasRule(t, vs, "response-writer-unwrap")

	good := `package server
import "net/http"
type goodWriter struct{ http.ResponseWriter }
func (w *goodWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *goodWriter) Write(p []byte) (int, error) { return w.ResponseWriter.Write(p) }
`
	if vs := checkSnippet(t, "internal/server/good.go", good); len(vs) != 0 {
		t.Fatalf("expected zero violations on good writer, got %+v", vs)
	}
}

func TestRelayClientAndOTelRules(t *testing.T) {
	bad := `package relay
import (
	"context"
	"net/http"
	"time"
)
func newClient() *http.Client { return &http.Client{Timeout: 5 * time.Second} }
func doStream(c *http.Client, req *http.Request) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(req.Context(), time.Second)
	defer cancel()
	return c.Do(req.Clone(ctx))
}
type rec interface {
	RecordStreamFirstToken(context.Context, string, string, string, float64)
}
func record(r rec, d time.Duration) {
	r.RecordStreamFirstToken(context.Background(), "m", "m", "c", float64(d.Milliseconds()))
}
`
	vs := checkSnippet(t, "internal/relay/bad.go", bad)
	assertHasRule(t, vs, "relay-no-global-http-client-timeout")
	assertHasRule(t, vs, "relay-no-defer-cancel-on-response-stream")
	assertHasRule(t, vs, "otel-seconds-unit")
}

func TestSlogPrivacyAndGlossaryRules(t *testing.T) {
	bad := `package domain
import "log/slog"
type AccountDTO struct {
	CreditBalance int64 ` + "`json:\"credit_balance\"`" + `
}
type target struct{ APIKey string }
func logStuff(logger *slog.Logger, rawBody []byte, t target) {
	logger.Info("bad", slog.String("messages", "hi"), slog.Any("body", rawBody), slog.String("k", t.APIKey))
}
`
	vs := checkSnippet(t, "internal/domain/bad.go", bad)
	assertHasRule(t, vs, "glossary-term")
	assertHasRule(t, vs, "slog-privacy")
}

func TestBoundedBodyReadAndHandlerClientRules(t *testing.T) {
	bad := `package admin
import (
	"io"
	"net/http"
	"time"
	"github.com/gin-gonic/gin"
)
func probe(c *gin.Context, req *http.Request) {
	cl := &http.Client{Timeout: 5 * time.Second}
	resp, _ := cl.Do(req)
	_, _ = io.ReadAll(resp.Body)
}
`
	vs := checkSnippet(t, "internal/admin/bad_probe.go", bad)
	assertHasRule(t, vs, "no-per-request-http-client")
	assertHasRule(t, vs, "bounded-body-read")
}

func TestRepoPassesGwlint(t *testing.T) {
	dirs, err := expandTargets([]string{"../.."})
	if err != nil {
		t.Fatalf("expandTargets: %v", err)
	}
	// Resolve backend root relative to cmd/gwlint.
	backendDirs, err := expandTargets([]string{"../../..."})
	if err != nil {
		t.Fatalf("expandTargets recursive: %v", err)
	}
	_ = dirs
	var all []Violation
	for _, d := range backendDirs {
		if strings.Contains(filepath.ToSlash(d), "/internal/archcheck") {
			continue
		}
		vs, err := checkDir(d)
		if err != nil {
			t.Fatalf("checkDir(%s): %v", d, err)
		}
		all = append(all, vs...)
	}
	if len(all) > 0 {
		t.Fatalf("expected repo to pass gwlint, got violations:\n%v", all)
	}
}
