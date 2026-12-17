package extasset

import (
	"crypto/sha256"
	"fmt"
	"mime"
	"net/http"
	"path"
	"strings"

	"github.com/term-llm/term-llm/internal/app/serve/wire"
	"github.com/term-llm/term-llm/internal/extensions"
)

// Serve answers /extensions/<generation>/<id>/<file> from m's current
// snapshot. Callers must authenticate the request first.
func Serve(w http.ResponseWriter, r *http.Request, m *extensions.Manager) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(405)
		return
	}
	parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/extensions/"), "/", 2)
	if len(parts) != 2 {
		http.NotFound(w, r)
		return
	}
	data, ok := m.Asset(parts[0], parts[1])
	if !ok {
		http.Error(w, "Extension asset unavailable. Reload the page to use the current extensions.", http.StatusGone)
		return
	}
	t := mime.TypeByExtension(path.Ext(parts[1]))
	if path.Ext(parts[1]) == ".js" || path.Ext(parts[1]) == ".mjs" {
		t = "text/javascript; charset=utf-8"
	}
	if t == "" {
		t = "application/octet-stream"
	}
	w.Header().Set("Content-Type", t)
	// The generation identifies the snapshot, but does not grant continued
	// access. Revalidate only after auth and the current-generation check.
	etag := fmt.Sprintf(`"%x"`, sha256.Sum256([]byte(parts[0]+"/"+parts[1])))
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Set("ETag", etag)
	if wire.ETagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if r.Method == http.MethodGet {
		_, _ = w.Write(data)
	}
}
