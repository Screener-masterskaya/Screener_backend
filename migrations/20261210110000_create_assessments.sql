-- +goose Up
ALTER TABLE level_requirements
    ADD CONSTRAINT level_requirements_version_id_unique UNIQUE (matrix_version_id, id);

CREATE TABLE user_matrices (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    matrix_version_id uuid NOT NULL REFERENCES matrix_versions(id) ON DELETE RESTRICT,
    current_level_id uuid NOT NULL,
    target_level_id uuid NOT NULL,
    status text NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'archived')),
    UNIQUE (matrix_version_id, id),
    FOREIGN KEY (matrix_version_id, current_level_id) REFERENCES levels(matrix_version_id, id),
    FOREIGN KEY (matrix_version_id, target_level_id) REFERENCES levels(matrix_version_id, id)
);
CREATE INDEX user_matrices_user_id_idx ON user_matrices(user_id);

CREATE TABLE assessments (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    user_matrix_id uuid NOT NULL,
    matrix_version_id uuid NOT NULL,
    created_by uuid NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    type text NOT NULL DEFAULT 'self' CHECK (type IN ('self', 'manager', 'peer', 'confirmed')),
    period_from date NOT NULL,
    period_to date NOT NULL,
    status text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'submitted', 'cancelled')),
    created_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CHECK (period_from <= period_to),
    UNIQUE (matrix_version_id, id),
    FOREIGN KEY (matrix_version_id, user_matrix_id) REFERENCES user_matrices(matrix_version_id, id)
);
CREATE UNIQUE INDEX assessments_one_draft_per_period
    ON assessments (user_matrix_id, type, period_from, period_to) WHERE status = 'draft';

CREATE TABLE assessment_items (
    assessment_id uuid NOT NULL,
    matrix_version_id uuid NOT NULL,
    requirement_id uuid NOT NULL,
    criterion_text text NOT NULL CHECK (criterion_text <> ''),
    score integer CHECK (score >= 0),
    comment text NOT NULL DEFAULT '',
    PRIMARY KEY (assessment_id, requirement_id),
    FOREIGN KEY (matrix_version_id, assessment_id) REFERENCES assessments(matrix_version_id, id),
    FOREIGN KEY (matrix_version_id, requirement_id) REFERENCES level_requirements(matrix_version_id, id)
);

-- +goose Down
DROP TABLE assessment_items;
DROP TABLE assessments;
DROP TABLE user_matrices;
ALTER TABLE level_requirements DROP CONSTRAINT level_requirements_version_id_unique;
