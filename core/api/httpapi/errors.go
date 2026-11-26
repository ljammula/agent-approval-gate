package httpapi

import (
	"net/http"

	"github.com/ljammula/agent-approval-gate/core/api/wire"
)

// writeError sends err as {"error": text} with the status wire's table gives it. An error the
// table does not list is logged and the caller sees only "internal".
func (s *server) writeError(w http.ResponseWriter, r *http.Request, err error) {
	if !wire.Known(err) {
		s.Log.Error("request failed", "method", r.Method, "path", r.URL.Path, "err", err)
	}
	writeJSON(w, wire.Status(err), map[string]string{"error": wire.Message(err)})
}
