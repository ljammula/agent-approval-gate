-- +goose Up
-- request_hash: a fingerprint of the arguments and expectations as the agent sent them, before the
-- kind's Anchor, so a repeat of the request matches. Added with a default, so the version that
-- does not know it keeps working; '' means a row stored without one.
ALTER TABLE interventions ADD COLUMN request_hash text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE interventions DROP COLUMN request_hash;
