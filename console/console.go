// Package console serves the approval console: one static page that lets a person with a token
// read pending proposals and reports and approve, reject or acknowledge them through the /v1 API.
// It holds no state and imports nothing from the rest of the module.
package console

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed static
var assets embed.FS

// headers are set on every response: the page runs only its own scripts and styles and talks only
// to its own origin.
var headers = map[string]string{
	"Content-Security-Policy": "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'",
	"X-Frame-Options":         "DENY",
	"X-Content-Type-Options":  "nosniff",
	"Referrer-Policy":         "no-referrer",
	"Cache-Control":           "no-store",
}

var contentTypes = map[string]string{
	".html": "text/html; charset=utf-8",
	".css":  "text/css; charset=utf-8",
	".js":   "text/javascript; charset=utf-8",
}

// served reports the content type of a file the console serves; the node tests beside the page
// are not served.
func served(name string) (string, bool) {
	if strings.HasSuffix(name, ".test.js") {
		return "", false
	}
	i := strings.LastIndex(name, ".")
	if i < 0 {
		return "", false
	}
	ct, ok := contentTypes[name[i:]]
	return ct, ok
}

// Handler serves the console under /console/. Mount it at "/console/" and, as a redirect, "/console".
func Handler() http.Handler {
	static, err := fs.Sub(assets, "static")
	if err != nil {
		panic(err)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for k, v := range headers {
			w.Header().Set(k, v)
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/console/")
		if name == "" {
			name = "index.html"
		}
		ct, ok := served(name)
		data, err := fs.ReadFile(static, name)
		if !ok || err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", ct)
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write(data)
		}
	})
}
