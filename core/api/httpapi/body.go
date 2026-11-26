package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/google/uuid"

	"github.com/ljammula/agent-approval-gate/core/api/wire"
)

// noteBody is the body of a decision.
type noteBody struct {
	Note string `json:"note"`
}

// readNote reads a request body that must be one JSON object with only a "note" field, at most
// MaxBodyBytes long.
func readNote(r *http.Request) (string, error) {
	raw, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, MaxBodyBytes))
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		return "", wire.BadRequest("body is larger than %d bytes", MaxBodyBytes)
	case err != nil:
		return "", wire.BadRequest("body cannot be read")
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '{' {
		return "", wire.BadRequest("body must be a JSON object")
	}
	var b noteBody
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&b); err != nil {
		return "", wire.BadRequest("body is not the expected JSON object: %v", err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return "", wire.BadRequest("body must be one JSON object and nothing after it")
	}
	return b.Note, nil
}

// pathID parses the {id} of the route.
func pathID(r *http.Request) (uuid.UUID, error) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return uuid.Nil, wire.BadRequest("id is not a UUID")
	}
	return id, nil
}
