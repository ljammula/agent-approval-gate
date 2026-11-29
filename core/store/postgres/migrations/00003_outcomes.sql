-- +goose Up
-- outcomes: whether an executed intervention reached its goal by its deadline. One row per
-- intervention; it is opened pending (or no_goal, already settled) and settled once.
CREATE TABLE outcomes (
    seq bigserial NOT NULL,
    intervention_id uuid PRIMARY KEY
        CONSTRAINT outcomes_intervention_exists REFERENCES interventions (id),
    kind text NOT NULL,
    subject_kind text NOT NULL,
    subject_id text NOT NULL,
    goal text NOT NULL,
    status text NOT NULL,
    reason text NOT NULL DEFAULT '',
    executed_at timestamptz NOT NULL,
    deadline timestamptz,
    settled_at timestamptz,
    read_failures int NOT NULL DEFAULT 0,
    CONSTRAINT outcomes_status_known CHECK (status IN ('pending', 'met', 'missed', 'unknown', 'no_goal')),
    -- a pending row has a deadline and is not settled; every other row is settled
    CONSTRAINT outcomes_settled_matches_status CHECK (
        (status = 'pending' AND deadline IS NOT NULL AND settled_at IS NULL)
        OR (status <> 'pending' AND settled_at IS NOT NULL))
);

CREATE INDEX outcomes_due ON outcomes (deadline) WHERE status = 'pending';
CREATE INDEX outcomes_executed ON outcomes (executed_at DESC, seq DESC);
CREATE INDEX outcomes_subject ON outcomes (subject_kind, subject_id, executed_at DESC);

-- +goose Down
DROP TABLE outcomes;
