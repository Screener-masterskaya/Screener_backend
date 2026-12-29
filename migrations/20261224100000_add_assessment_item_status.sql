-- +goose Up
ALTER TABLE assessment_items
    ADD COLUMN na_reason text,
    ADD COLUMN status text GENERATED ALWAYS AS (
        CASE
            WHEN na_reason IS NOT NULL THEN 'not_applicable'
            WHEN score IS NOT NULL THEN 'scored'
            ELSE 'unassessed'
        END
    ) STORED,
    ADD CONSTRAINT assessment_items_na_reason_valid CHECK (
        na_reason IS NULL OR (score IS NULL AND na_reason ~ '[^[:space:]]')
    );

-- +goose Down
ALTER TABLE assessment_items
    DROP CONSTRAINT assessment_items_na_reason_valid,
    DROP COLUMN status,
    DROP COLUMN na_reason;
