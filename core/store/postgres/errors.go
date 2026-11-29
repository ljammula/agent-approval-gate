package postgres

import (
	"errors"
	"fmt"
	"strings"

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
	outcomesExists    = "outcomes_intervention_exists"
	foreignKeyViol    = "23503"
	programLimit      = "54000"
)

// mapTaskError turns a refused insert into the router or gate error for the rule it broke. A
// task row the database itself refuses (data exception class 22, an integrity violation of class
// 23 other than the mapped primary key, or 54000 program limit exceeded such as a btree row too
// large) is router.ErrUnstorableTask, so one bad alert does not stall the claims behind it.
func mapTaskError(err error) error {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return err
	}
	switch {
	case pg.Code == uniqueViolation && pg.ConstraintName == tasksPrimaryKey:
		return fmt.Errorf("%w: task id is already stored", gate.ErrInvalid)
	case strings.HasPrefix(pg.Code, "22"), strings.HasPrefix(pg.Code, "23"), pg.Code == programLimit:
		return fmt.Errorf("%w: %s", router.ErrUnstorableTask, pg.Message)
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

// mapOutcomeError turns a refused insert into the gate error for the rule it broke.
func mapOutcomeError(err error) error {
	var pg *pgconn.PgError
	switch {
	case !errors.As(err, &pg):
	case pg.Code == foreignKeyViol && pg.ConstraintName == outcomesExists:
		return gate.ErrNotFound
	case pg.Code == checkViolation:
		return fmt.Errorf("%w: %s", gate.ErrInvalid, pg.Message)
	}
	return err
}
