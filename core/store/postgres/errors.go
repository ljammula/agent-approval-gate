package postgres

import (
	"errors"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ljammula/agent-approval-gate/core/gate"
)

const (
	uniqueViolation  = "23505"
	keyConstraint    = "interventions_client_key"
	pendingIndexName = "interventions_one_pending_per_subject"
)

// mapCreateError turns a unique violation into the gate error for the rule it broke.
func mapCreateError(err error) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != uniqueViolation {
		return err
	}
	switch pg.ConstraintName {
	case keyConstraint:
		return gate.ErrDuplicateKey
	case pendingIndexName:
		return gate.ErrPendingExists
	}
	return err
}
