package webui

import (
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
)

// IsReservedGatewayPath reports whether p belongs to API, probe, metrics, or debug namespaces
// that must never fall back to the SPA index.html.
func IsReservedGatewayPath(p string) bool {
	if p == "" {
		return false
	}
	clean := path.Clean("/" + p)
	for _, prefix := range []string{"/v1", "/admin/v1", "/metrics", "/healthz", "/readyz", "/debug"} {
		if clean == prefix || strings.HasPrefix(clean, prefix+"/") {
			return true
		}
	}
	return false
}

// NewSPAHandler serves built frontend assets from fsys with SPA history fallback for non-asset routes.
func NewSPAHandler(fsys fs.FS) http.Handler {
	if fsys == nil {
		return nil
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.NotFound(w, r)
			return
		}

		clean := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if clean == "" || clean == "." {
			clean = "index.html"
		}

		if info, err := fs.Stat(fsys, clean); err == nil && !info.IsDir() {
			serveFSFile(w, r, fsys, clean, info)
			return
		}

		// Missing static assets or files with explicit extensions should return 404 rather than HTML fallback.
		if strings.HasPrefix(clean, "assets/") || path.Ext(clean) != "" {
			http.NotFound(w, r)
			return
		}

		info, err := fs.Stat(fsys, "index.html")
		if err != nil || info.IsDir() {
			http.NotFound(w, r)
			return
		}
		serveFSFile(w, r, fsys, "index.html", info)
	})
}

func serveFSFile(w http.ResponseWriter, r *http.Request, fsys fs.FS, filePath string, info fs.FileInfo) {
	f, err := fsys.Open(filePath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer func() { _ = f.Close() }()

	if strings.HasPrefix(filePath, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else if filePath == "index.html" {
		w.Header().Set("Cache-Control", "no-cache")
	}

	if ct := mime.TypeByExtension(path.Ext(filePath)); ct != "" {
		w.Header().Set("Content-Type", ct)
	}

	if rs, ok := f.(io.ReadSeeker); ok {
		http.ServeContent(w, r, info.Name(), info.ModTime(), rs)
		return
	}

	data, err := io.ReadAll(f)
	if err != nil {
		http.Error(w, "failed to read asset", http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}
