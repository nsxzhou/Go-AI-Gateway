package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestIsReservedGatewayPath(t *testing.T) {
	reserved := []string{"/v1", "/v1/chat/completions", "/admin/v1/tenants", "/metrics", "/healthz", "/readyz", "/debug/pprof/goroutine"}
	for _, p := range reserved {
		if !IsReservedGatewayPath(p) {
			t.Fatalf("expected %q to be reserved", p)
		}
	}
	allowed := []string{"/", "/login", "/dashboard", "/tenants", "/routing", "/ledger", "/playground", "/assets/app.js"}
	for _, p := range allowed {
		if IsReservedGatewayPath(p) {
			t.Fatalf("expected %q NOT to be reserved", p)
		}
	}
}

func TestSPAHandlerAssetsAndFallback(t *testing.T) {
	fsys := fstest.MapFS{
		"index.html":    {Data: []byte("<html><body>SPA</body></html>")},
		"assets/app.js": {Data: []byte("console.log('ok');")},
	}
	h := NewSPAHandler(fsys)

	// Root serves index.html with no-cache.
	recRoot := httptest.NewRecorder()
	h.ServeHTTP(recRoot, httptest.NewRequest(http.MethodGet, "/", nil))
	if recRoot.Code != http.StatusOK || !strings.Contains(recRoot.Body.String(), "SPA") {
		t.Fatalf("root failed: code=%d body=%s", recRoot.Code, recRoot.Body.String())
	}
	if cc := recRoot.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Fatalf("index Cache-Control = %q, want no-cache", cc)
	}

	// SPA route falls back to index.html.
	recRoute := httptest.NewRecorder()
	h.ServeHTTP(recRoute, httptest.NewRequest(http.MethodGet, "/dashboard", nil))
	if recRoute.Code != http.StatusOK || !strings.Contains(recRoute.Body.String(), "SPA") {
		t.Fatalf("SPA fallback failed: code=%d body=%s", recRoute.Code, recRoute.Body.String())
	}

	// Asset serves immutable cache header.
	recAsset := httptest.NewRecorder()
	h.ServeHTTP(recAsset, httptest.NewRequest(http.MethodGet, "/assets/app.js", nil))
	if recAsset.Code != http.StatusOK || !strings.Contains(recAsset.Body.String(), "console.log") {
		t.Fatalf("asset failed: code=%d body=%s", recAsset.Code, recAsset.Body.String())
	}
	if cc := recAsset.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Fatalf("asset Cache-Control = %q, want immutable", cc)
	}

	// Missing asset returns 404 (not index.html).
	recMissing := httptest.NewRecorder()
	h.ServeHTTP(recMissing, httptest.NewRequest(http.MethodGet, "/assets/missing.js", nil))
	if recMissing.Code != http.StatusNotFound {
		t.Fatalf("missing asset status = %d, want 404", recMissing.Code)
	}
}
