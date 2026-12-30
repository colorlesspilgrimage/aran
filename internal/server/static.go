package server

import (
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// handleUI serves the built SPA from the UI bundle directory, falling back to
// index.html for client-side routes. When the bundle is absent it 404s.
func (s *Server) handleUI(w http.ResponseWriter, r *http.Request) {
	dir := s.cfg.UIDir
	if dir == "" {
		dir = "./ui/dist"
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		http.NotFound(w, r)
		return
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	rel := strings.TrimPrefix(r.URL.Path, "/ui/")
	rel = strings.TrimPrefix(rel, "/")
	clean := strings.TrimPrefix(path.Clean("/"+rel), "/")
	if clean == "." {
		clean = ""
	}

	inner := filepath.Join(absDir, filepath.FromSlash(clean))
	if clean != "" && inner != absDir && !strings.HasPrefix(inner, absDir+string(os.PathSeparator)) {
		http.NotFound(w, r)
		return
	}

	if clean != "" {
		if fi, err := os.Stat(inner); err == nil && !fi.IsDir() {
			http.ServeFile(w, r, inner)
			return
		}
	}

	index := filepath.Join(absDir, "index.html")
	if fi, err := os.Stat(index); err != nil || fi.IsDir() {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, index)
}
