//go:build embed_webui

package webui

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed all:dist
var embeddedFS embed.FS

// Handler returns the embedded frontend SPA handler compiled via -tags embed_webui.
func Handler() http.Handler {
	sub, err := fs.Sub(embeddedFS, "dist")
	if err != nil {
		return nil
	}
	return NewSPAHandler(sub)
}
