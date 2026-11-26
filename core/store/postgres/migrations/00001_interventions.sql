-- +goose Up
-- interventions: the ledger of what agents proposed to do and what became of it. The unique
-- indexes carry the gate's race rules: one pending intervention per subject and one per
-- (proposer, client key).
CREATE TABLE interventions (
    seq bigserial NOT NULL,
    id uuid PRIMARY KEY,
    kind text NOT NULL,
    subject_kind text NOT NULL,
    subject_id text NOT NULL,
    reason text NOT NULL,
    evidence text[] NOT NULL,
    expect jsonb NOT NULL,
    args jsonb,
    status text NOT NULL,
    proposed_by text NOT NULL,
    client_key text NOT NULL,
    decided_by text NOT NULL DEFAULT '',
    decision_note text NOT NULL DEFAULT '',
    outcome text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    decided_at timestamptz,
    executed_at timestamptz,
    CONSTRAINT interventions_status_known CHECK (status IN
        ('pending_approval', 'executed', 'refused', 'rejected', 'expired', 'denied', 'failed')),
    CONSTRAINT interventions_client_key UNIQUE (proposed_by, client_key)
);

CREATE UNIQUE INDEX interventions_one_pending_per_subject ON interventions (subject_kind, subject_id)
    WHERE status = 'pending_approval';
CREATE INDEX interventions_created ON interventions (created_at DESC, seq DESC);
CREATE INDEX interventions_status ON interventions (status, created_at DESC);
CREATE INDEX interventions_subject ON interventions (subject_kind, subject_id, created_at DESC);

-- +goose Down
DROP TABLE interventions;
