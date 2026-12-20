package web

import "net/http"

// staticFiles are the page's own files, by the path each is served at:
// the empty shell and what it loads. They are the same bytes for everyone
// and hold no data, so the guard serves them without the key; the page
// asks for everything else with it.
var staticFiles = map[string]struct{ file, contentType string }{
	"/":            {"ui/index.html", "text/html; charset=utf-8"},
	"/app.css":     {"ui/app.css", "text/css; charset=utf-8"},
	"/app.js":      {"ui/app.js", "text/javascript; charset=utf-8"},
	"/theme.js":    {"ui/theme.js", "text/javascript; charset=utf-8"},
	"/art.js":      {"ui/art.js", "text/javascript; charset=utf-8"},
	"/art.css":     {"ui/art.css", "text/css; charset=utf-8"},
	"/favicon.svg": {"ui/favicon.svg", "image/svg+xml"},
}

// isStatic reports whether path is one of the page's own files.
func isStatic(path string) bool {
	_, ok := staticFiles[path]
	return ok
}

// registerStatic wires the routes that serve the page out of the embedded
// filesystem, each with the content type it is, and nothing else: any
// other path falls through the mux and is a 404. The version is no longer
// needed here, since the page reads it from the view like every other
// fact it shows.
func registerStatic(mux *http.ServeMux, _ string) {
	for path, f := range staticFiles {
		pattern := "GET " + path
		if path == "/" {
			pattern = "GET /{$}"
		}
		mux.HandleFunc(pattern, serveEmbedded(f.file, f.contentType))
	}
}

// serveEmbedded answers with one file from the embedded filesystem. The
// content type is written out rather than guessed, because the responses
// carry X-Content-Type-Options: nosniff and a wrong guess would leave the
// browser with a stylesheet or a script it refuses to use.
func serveEmbedded(name, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := uiFS.ReadFile(name)
		if err != nil {
			http.Error(w, "that part of the page is missing from this build", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", contentType)
		_, _ = w.Write(body)
	}
}
