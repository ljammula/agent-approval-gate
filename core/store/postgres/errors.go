package postgres

import (
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ljammula/agent-approval-gate/core/gate"
	"github.com/ljammula/agent-approval-gate/core/router"
)

const (
	uniqueViolation  = "23505"
	checkViolation   = "23514"
	keyConstraint    = "interventions_client_key"
	pendingIndexName = "interventions_one_pending_per_subject"
	primaryKey       = "interventions_pkey"
)

// mapCreateError turns a constraint violation into the gate error for the rule it broke. When a
// row breaks both unique rules, Postgres checks the client key first (its index is created
// first); the store contract pins that precedence.
func mapCreateError(err error) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return err
	}
	switch {
	case pg.Code == uniqueViolation && pg.ConstraintName == keyConstraint:
		return gate.ErrDuplicateKey
	case pg.Code == uniqueViolation && pg.ConstraintName == pendingIndexName:
		return gate.ErrPendingExists
	case pg.Code == uniqueViolation && pg.ConstraintName == primaryKey:
		return fmt.Errorf("%w: id is already stored", gate.ErrInvalid)
	case pg.Code == checkViolation:
		return fmt.Errorf("%w: %s", gate.ErrInvalid, pg.Message)
	}
	return err
}

const (
	tasksPrimaryKey   = "tasks_pkey"
	reportsPrimaryKey = "reports_pkey"
	reportsTaskExists = "reports_task_exists"
	foreignKeyViol    = "23503"
)

// mapTaskError turns a constraint violation into the router or gate error for the rule it broke.
func mapTaskError(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == uniqueViolation && pg.ConstraintName == tasksPrimaryKey {
		return fmt.Errorf("%w: task id is already stored", gate.ErrInvalid)
	}
	return err
}

// mapReportError turns a constraint violation into the router or gate error for the rule it broke.
func mapReportError(err error) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return err
	}
	switch {
	case pg.Code == foreignKeyViol && pg.ConstraintName == reportsTaskExists:
		return router.ErrTaskNotFound
	case pg.Code == uniqueViolation && pg.ConstraintName == reportsPrimaryKey:
		return fmt.Errorf("%w: report id is already stored", gate.ErrInvalid)
	}
	return err
}
