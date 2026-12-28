-- +goose Up

ALTER TABLE assessments
    ADD COLUMN submitted_at timestamptz;

CREATE TABLE evidence_revisions (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    evidence_id uuid NOT NULL REFERENCES evidence(id) ON DELETE RESTRICT,
    revision integer NOT NULL CHECK (revision >= 1),
    title text NOT NULL CHECK (title <> ''),
    description text,
    fact_type_id uuid NOT NULL REFERENCES fact_types(id) ON DELETE RESTRICT,
    period_from date NOT NULL,
    period_to date NOT NULL,
    source text NOT NULL,
    source_url text,
    status text NOT NULL CHECK (status IN ('suggested', 'accepted', 'edited', 'rejected')),
    created_by uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CHECK (period_from <= period_to),
    UNIQUE (evidence_id, revision)
);

CREATE INDEX evidence_revisions_evidence_idx ON evidence_revisions (evidence_id, revision DESC);

CREATE TABLE assessment_item_evidence (
    assessment_id uuid NOT NULL,
    requirement_id uuid NOT NULL,
    evidence_id uuid NOT NULL REFERENCES evidence(id) ON DELETE RESTRICT,
    evidence_revision_id uuid REFERENCES evidence_revisions(id) ON DELETE RESTRICT,
    attached_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    PRIMARY KEY (assessment_id, requirement_id, evidence_id),
    FOREIGN KEY (assessment_id, requirement_id) REFERENCES assessment_items(assessment_id, requirement_id) ON DELETE CASCADE
);

CREATE INDEX assessment_item_evidence_evidence_idx ON assessment_item_evidence (evidence_id);

-- +goose Down

DROP TABLE assessment_item_evidence;
DROP TABLE evidence_revisions;
ALTER TABLE assessments DROP COLUMN submitted_at;
