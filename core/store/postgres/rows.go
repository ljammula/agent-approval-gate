package postgres

import (
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ljammula/agent-approval-gate/core/gate"
)

const columns = `id, kind, subject_kind, subject_id, reason, evidence, expect, args, status,
	proposed_by, client_key, decided_by, decision_note, outcome,
	created_at, expires_at, decided_at, executed_at, claim_token, request_hash`

// micro is t in UTC at the precision Postgres keeps.
func micro(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }

func microPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	m := micro(*t)
	return &m
}

// encodeJSON is the jsonb value for v: nil (SQL NULL) when v is nil.
func encodeJSON[M ~map[string]V, V any](v M) (any, error) {
	if v == nil {
		return nil, nil
	}
	return json.Marshal(v)
}

func evidenceOrEmpty(e []string) []string {
	if e == nil {
		return []string{}
	}
	return e
}

func decodeJSON[M ~map[string]V, V any](raw []byte) (M, error) {
	if raw == nil {
		return nil, nil
	}
	var m M
	err := json.Unmarshal(raw, &m)
	return m, err
}

func scan(row pgx.Row) (gate.Intervention, error) {
	var iv gate.Intervention
	var kind, status string
	var expect, args []byte
	err := row.Scan(&iv.ID, &kind, &iv.Subject.Kind, &iv.Subject.ID, &iv.Reason, &iv.Evidence, &expect, &args, &status,
		&iv.ProposedBy, &iv.ClientKey, &iv.DecidedBy, &iv.DecisionNote, &iv.Outcome,
		&iv.CreatedAt, &iv.ExpiresAt, &iv.DecidedAt, &iv.ExecutedAt, &iv.ClaimToken, &iv.RequestHash)
	if err != nil {
		return gate.Intervention{}, err
	}
	iv.Kind, iv.Status = gate.Kind(kind), gate.Status(status)
	iv.CreatedAt, iv.ExpiresAt = micro(iv.CreatedAt), micro(iv.ExpiresAt)
	iv.DecidedAt, iv.ExecutedAt = microPtr(iv.DecidedAt), microPtr(iv.ExecutedAt)
	if iv.Expect, err = decodeJSON[map[string]string](expect); err != nil {
		return gate.Intervention{}, err
	}
	if iv.Args, err = decodeJSON[map[string]any](args); err != nil {
		return gate.Intervention{}, err
	}
	return iv, nil
}
