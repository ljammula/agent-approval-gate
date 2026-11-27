package app

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRoutesServeTheConsoleAndHealthWithoutATokenButNotTheAPI(t *testing.T) {
	refuse := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) })
	mux := routes(refuse, refuse)
	for path, want := range map[string]int{"/console/": 200, "/healthz": 200, "/v1/interventions": 401, "/mcp": 401} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != want {
			t.Errorf("GET %s = %d, want %d", path, rec.Code, want)
		}
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/console", nil))
	if rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/console/" {
		t.Errorf("GET /console = %d %q, want a redirect to /console/", rec.Code, rec.Header().Get("Location"))
	}
}
