-- +goose Up
-- tasks: what the router handed to agents. ClaimTask counts the budget, checks the dedupe window
-- and inserts in one transaction under an advisory lock per agent, so two claims never overspend.
CREATE TABLE tasks (
    seq bigserial NOT NULL,
    id uuid PRIMARY KEY,
    agent text NOT NULL,
    kind text NOT NULL,
    subject_kind text NOT NULL,
    subject_id text NOT NULL,
    payload jsonb NOT NULL,
    priority int NOT NULL,
    claimed_at timestamptz NOT NULL,
    outcome text,
    note text,
    finished_at timestamptz
);

CREATE INDEX tasks_agent_claimed ON tasks (agent, claimed_at DESC);
CREATE INDEX tasks_subject_claimed ON tasks (kind, subject_kind, subject_id, claimed_at DESC);

-- reports: one per task, written by the task's agent and acknowledged once by a person.
CREATE TABLE reports (
    seq bigserial NOT NULL,
    id uuid PRIMARY KEY,
    task_id uuid NOT NULL
        CONSTRAINT reports_one_per_task UNIQUE
        CONSTRAINT reports_task_exists REFERENCES tasks (id),
    agent text NOT NULL,
    subject_kind text NOT NULL,
    subject_id text NOT NULL,
    title text NOT NULL,
    body text NOT NULL,
    evidence text[] NOT NULL,
    created_at timestamptz NOT NULL,
    acked_by text NOT NULL DEFAULT '',
    ack_note text NOT NULL DEFAULT '',
    acked_at timestamptz
);

CREATE INDEX reports_created ON reports (created_at DESC, seq DESC);
CREATE INDEX reports_agent_created ON reports (agent, created_at DESC, seq DESC);

-- +goose Down
DROP TABLE reports;
DROP TABLE tasks;
