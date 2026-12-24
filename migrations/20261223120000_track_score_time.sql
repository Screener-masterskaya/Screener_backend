-- +goose Up
ALTER TABLE assessment_items ADD COLUMN scored_at timestamptz;

-- +goose Down
ALTER TABLE assessment_items DROP COLUMN scored_at;
