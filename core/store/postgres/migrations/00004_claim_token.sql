-- +goose Up
-- claim_token: which Claim call won the row. The gate sets it so a caller whose reply was lost can
-- tell its own claim from another's; the zero uuid means unclaimed.
ALTER TABLE interventions ADD COLUMN claim_token uuid NOT NULL DEFAULT '00000000-0000-0000-0000-000000000000';

-- +goose Down
ALTER TABLE interventions DROP COLUMN claim_token;
