-- +goose Up
-- The stores never remove a ledger row, change one only while it is unfinished, and never change what
-- it recorded. These triggers hold every other writer to that, such as a person at a SQL prompt.
-- A later column that is part of what a row recorded must be added to its table's _fixed trigger.
-- +goose StatementBegin
CREATE FUNCTION refuse_ledger_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION '% refused on %: %', TG_OP, TG_TABLE_NAME, TG_ARGV[0];
END
$$;
-- +goose StatementEnd

-- executed_args: the arguments that ran, kept apart so that recording an execution leaves args as
-- proposed. NULL means the row holds none of its own, and args are what ran or will run.
ALTER TABLE interventions ADD COLUMN executed_args jsonb,
    ADD CONSTRAINT interventions_executed_args_match_status CHECK (executed_args IS NULL OR status = 'executed');

-- _kept fires per statement: TRUNCATE allows nothing else, and a DELETE that matches no row fails too.
CREATE TRIGGER interventions_kept BEFORE DELETE OR TRUNCATE ON interventions
    EXECUTE FUNCTION refuse_ledger_change('ledger rows are never removed');
CREATE TRIGGER tasks_kept BEFORE DELETE OR TRUNCATE ON tasks
    EXECUTE FUNCTION refuse_ledger_change('ledger rows are never removed');
CREATE TRIGGER reports_kept BEFORE DELETE OR TRUNCATE ON reports
    EXECUTE FUNCTION refuse_ledger_change('ledger rows are never removed');
CREATE TRIGGER outcomes_kept BEFORE DELETE OR TRUNCATE ON outcomes
    EXECUTE FUNCTION refuse_ledger_change('ledger rows are never removed');

-- _finished and _fixed fire per row, so the loser of a race still matches no row and gets no error.
CREATE TRIGGER interventions_finished BEFORE UPDATE ON interventions FOR EACH ROW
    WHEN (OLD.status <> 'pending_approval')
    EXECUTE FUNCTION refuse_ledger_change('the row is finished');
CREATE TRIGGER tasks_finished BEFORE UPDATE ON tasks FOR EACH ROW
    WHEN (OLD.finished_at IS NOT NULL)
    EXECUTE FUNCTION refuse_ledger_change('the row is finished');
CREATE TRIGGER reports_finished BEFORE UPDATE ON reports FOR EACH ROW
    WHEN (OLD.acked_at IS NOT NULL)
    EXECUTE FUNCTION refuse_ledger_change('the row is finished');
CREATE TRIGGER outcomes_finished BEFORE UPDATE ON outcomes FOR EACH ROW
    WHEN (OLD.status <> 'pending')
    EXECUTE FUNCTION refuse_ledger_change('the row is finished');

CREATE TRIGGER interventions_fixed BEFORE UPDATE ON interventions FOR EACH ROW
    WHEN ((OLD.id, OLD.seq, OLD.kind, OLD.subject_kind, OLD.subject_id, OLD.reason, OLD.evidence, OLD.expect,
           OLD.args, OLD.proposed_by, OLD.client_key, OLD.created_at)
          IS DISTINCT FROM
          (NEW.id, NEW.seq, NEW.kind, NEW.subject_kind, NEW.subject_id, NEW.reason, NEW.evidence, NEW.expect,
           NEW.args, NEW.proposed_by, NEW.client_key, NEW.created_at))
    EXECUTE FUNCTION refuse_ledger_change('what was proposed is fixed');
CREATE TRIGGER tasks_fixed BEFORE UPDATE ON tasks FOR EACH ROW
    WHEN ((OLD.id, OLD.seq, OLD.agent, OLD.kind, OLD.subject_kind, OLD.subject_id, OLD.payload, OLD.priority,
           OLD.claimed_at)
          IS DISTINCT FROM
          (NEW.id, NEW.seq, NEW.agent, NEW.kind, NEW.subject_kind, NEW.subject_id, NEW.payload, NEW.priority,
           NEW.claimed_at))
    EXECUTE FUNCTION refuse_ledger_change('what was claimed is fixed');
CREATE TRIGGER reports_fixed BEFORE UPDATE ON reports FOR EACH ROW
    WHEN ((OLD.id, OLD.seq, OLD.task_id, OLD.agent, OLD.subject_kind, OLD.subject_id, OLD.title, OLD.body,
           OLD.evidence, OLD.created_at)
          IS DISTINCT FROM
          (NEW.id, NEW.seq, NEW.task_id, NEW.agent, NEW.subject_kind, NEW.subject_id, NEW.title, NEW.body,
           NEW.evidence, NEW.created_at))
    EXECUTE FUNCTION refuse_ledger_change('what was reported is fixed');
CREATE TRIGGER outcomes_fixed BEFORE UPDATE ON outcomes FOR EACH ROW
    WHEN ((OLD.seq, OLD.intervention_id, OLD.kind, OLD.subject_kind, OLD.subject_id, OLD.goal, OLD.executed_at,
           OLD.deadline)
          IS DISTINCT FROM
          (NEW.seq, NEW.intervention_id, NEW.kind, NEW.subject_kind, NEW.subject_id, NEW.goal, NEW.executed_at,
           NEW.deadline))
    EXECUTE FUNCTION refuse_ledger_change('the goal is fixed');

-- +goose Down
-- CASCADE also drops the triggers, which all use the function.
DROP FUNCTION refuse_ledger_change() CASCADE;
-- The version before keeps what ran in args, with no args as SQL NULL, so a rollback puts it back there.
UPDATE interventions SET args = NULLIF(executed_args, 'null') WHERE executed_args IS NOT NULL;
ALTER TABLE interventions DROP COLUMN executed_args;
