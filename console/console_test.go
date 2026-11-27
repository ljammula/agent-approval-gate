package console_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/ljammula/agent-approval-gate/console"
)

func get(t *testing.T, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	console.Handler().ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec
}

func TestEachAssetIsServedWithItsTypeAndTheSecurityHeaders(t *testing.T) {
	for path, ct := range map[string]string{
		"/console/":                 "text/html; charset=utf-8",
		"/console/index.html":       "text/html; charset=utf-8",
		"/console/console.css":      "text/css; charset=utf-8",
		"/console/console.logic.js": "text/javascript; charset=utf-8",
		"/console/console.js":       "text/javascript; charset=utf-8",
	} {
		rec := get(t, "GET", path)
		if rec.Code != 200 || rec.Header().Get("Content-Type") != ct || rec.Body.Len() == 0 {
			t.Errorf("GET %s = %d %q (%d bytes), want 200 %q", path, rec.Code, rec.Header().Get("Content-Type"), rec.Body.Len(), ct)
		}
		for _, h := range []string{"Content-Security-Policy", "X-Frame-Options", "X-Content-Type-Options", "Referrer-Policy", "Cache-Control"} {
			if rec.Header().Get(h) == "" {
				t.Errorf("GET %s lacks %s", path, h)
			}
		}
	}
}

func TestUnknownPathsAndTestFilesAre404WithHeaders(t *testing.T) {
	for _, path := range []string{"/console/nope", "/console/console.logic.test.js", "/console/../go.mod", "/console/static/index.html"} {
		rec := get(t, "GET", path)
		if rec.Code != 404 || rec.Header().Get("Content-Security-Policy") == "" {
			t.Errorf("GET %s = %d, want 404 with headers", path, rec.Code)
		}
	}
}

func TestOnlyGetAndHeadAreServed(t *testing.T) {
	if rec := get(t, "POST", "/console/"); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST = %d, want 405", rec.Code)
	}
	if rec := get(t, "HEAD", "/console/"); rec.Code != 200 || rec.Body.Len() != 0 {
		t.Errorf("HEAD = %d with %d body bytes, want 200 and none", rec.Code, rec.Body.Len())
	}
}

func TestIndexHasNoInlineScriptHandlerOrStyle(t *testing.T) {
	rec := get(t, "GET", "/console/")
	body, _ := io.ReadAll(rec.Body)
	page := string(body)
	for _, m := range regexp.MustCompile(`(?i)<script\b[^>]*>`).FindAllString(page, -1) {
		if !strings.Contains(m, "src=") {
			t.Errorf("inline script tag %q", m)
		}
	}
	if regexp.MustCompile(`(?i)<script\b[^>]*>\s*[^<\s]`).MatchString(page) {
		t.Error("script tag with inline content")
	}
	if m := regexp.MustCompile(`(?i)\son[a-z]+\s*=`).FindString(page); m != "" {
		t.Errorf("inline event handler %q", m)
	}
	if regexp.MustCompile(`(?i)\sstyle\s*=|<style\b`).MatchString(page) {
		t.Error("inline style")
	}
}
