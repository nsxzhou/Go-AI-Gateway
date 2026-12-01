//go:build !embed_webui

package webui

import "net/http"

// Handler returns nil when compiled without -tags embed_webui so pure backend builds do not require frontend/dist.
func Handler() http.Handler {
	return nil
}
