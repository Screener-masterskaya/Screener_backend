-- +goose Up

-- Матрицы и их версии по ER-модели (docs/design/er-model.md) и жизненному циклу
-- (docs/design/matrix-lifecycle.md). Поле порядка называется position: order - зарезервированное слово SQL.

CREATE TABLE matrices (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    name text NOT NULL,
    description text NOT NULL DEFAULT '',
    scope text NOT NULL,
    owner_user_id uuid,
    owner_organization_id uuid,
    visibility text NOT NULL,
    archived_at timestamptz,
    created_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT matrices_name_not_empty CHECK (name <> ''),
    CONSTRAINT matrices_scope_check CHECK (scope IN ('system', 'organization', 'personal')),
    CONSTRAINT matrices_visibility_check CHECK (visibility IN ('private', 'organization', 'public')),
    CONSTRAINT matrices_scope_owner_check CHECK (
        (scope = 'system' AND owner_user_id IS NULL AND owner_organization_id IS NULL)
            OR (scope = 'personal' AND owner_user_id IS NOT NULL AND owner_organization_id IS NULL)
            OR (scope = 'organization' AND owner_user_id IS NULL AND owner_organization_id IS NOT NULL)
        ),
    CONSTRAINT matrices_owner_user_id_fkey FOREIGN KEY (owner_user_id) REFERENCES users (id) ON DELETE RESTRICT,
    CONSTRAINT matrices_owner_organization_id_fkey FOREIGN KEY (owner_organization_id) REFERENCES organizations (id) ON DELETE RESTRICT
);

CREATE TABLE matrix_versions (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    matrix_id uuid NOT NULL,
    version_no integer NOT NULL,
    status text NOT NULL,
    published_at timestamptz,
    base_parent_version_id uuid,
    created_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT matrix_versions_version_no_positive CHECK (version_no >= 1),
    CONSTRAINT matrix_versions_status_check CHECK (status IN ('draft', 'published', 'archived')),
    CONSTRAINT matrix_versions_published_at_check CHECK (status <> 'published' OR published_at IS NOT NULL),
    CONSTRAINT matrix_versions_matrix_version_no_unique UNIQUE (matrix_id, version_no),
    CONSTRAINT matrix_versions_matrix_id_fkey FOREIGN KEY (matrix_id) REFERENCES matrices (id) ON DELETE RESTRICT,
    CONSTRAINT matrix_versions_base_parent_version_id_fkey FOREIGN KEY (base_parent_version_id) REFERENCES matrix_versions (id) ON DELETE RESTRICT
);

-- Не больше одного черновика и одной действующей версии на матрицу (lifecycle, § 10, инвариант 1)
CREATE UNIQUE INDEX matrix_versions_one_draft ON matrix_versions (matrix_id) WHERE status = 'draft';
CREATE UNIQUE INDEX matrix_versions_one_published ON matrix_versions (matrix_id) WHERE status = 'published';

-- Дочерние записи ссылаются на пару (matrix_version_id, id): составные FK не дают связать
-- требование, уровень и навык из разных версий (lifecycle, § 10, инвариант 2)
--
-- Уникальность position отложенная (DEFERRABLE INITIALLY IMMEDIATE): проверяется в конце
-- оператора, а не на каждой строке, поэтому перестановка в черновике проходит одним UPDATE.
-- Внутри транзакции её можно отложить до COMMIT через SET CONSTRAINTS.

CREATE TABLE levels (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    matrix_version_id uuid NOT NULL,
    key text NOT NULL,
    name text NOT NULL,
    description text NOT NULL DEFAULT '',
    position integer NOT NULL,
    CONSTRAINT levels_key_kebab CHECK (key ~ '^[a-z0-9]+(-[a-z0-9]+)*$'),
    CONSTRAINT levels_name_not_empty CHECK (name <> ''),
    CONSTRAINT levels_version_key_unique UNIQUE (matrix_version_id, key),
    CONSTRAINT levels_version_position_unique UNIQUE (matrix_version_id, position) DEFERRABLE INITIALLY IMMEDIATE,
    CONSTRAINT levels_version_id_unique UNIQUE (matrix_version_id, id),
    CONSTRAINT levels_matrix_version_id_fkey FOREIGN KEY (matrix_version_id) REFERENCES matrix_versions (id) ON DELETE RESTRICT
);

CREATE TABLE competency_groups (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    matrix_version_id uuid NOT NULL,
    logical_id uuid NOT NULL,
    name text NOT NULL,
    weight double precision NOT NULL DEFAULT 1,
    position integer NOT NULL,
    CONSTRAINT competency_groups_name_not_empty CHECK (name <> ''),
    CONSTRAINT competency_groups_weight_range CHECK (weight >= 0 AND weight <= 1),
    CONSTRAINT competency_groups_version_logical_id_unique UNIQUE (matrix_version_id, logical_id),
    CONSTRAINT competency_groups_version_position_unique UNIQUE (matrix_version_id, position) DEFERRABLE INITIALLY IMMEDIATE,
    CONSTRAINT competency_groups_version_id_unique UNIQUE (matrix_version_id, id),
    CONSTRAINT competency_groups_matrix_version_id_fkey FOREIGN KEY (matrix_version_id) REFERENCES matrix_versions (id) ON DELETE RESTRICT
);

CREATE TABLE matrix_skills (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    matrix_version_id uuid NOT NULL,
    skill_id uuid NOT NULL,
    group_id uuid NOT NULL,
    weight double precision NOT NULL DEFAULT 1,
    required boolean NOT NULL DEFAULT true,
    active boolean NOT NULL DEFAULT true,
    position integer NOT NULL,
    CONSTRAINT matrix_skills_weight_range CHECK (weight >= 0 AND weight <= 1),
    -- Один навык не больше одного раза в версии (lifecycle, § 4)
    CONSTRAINT matrix_skills_version_skill_unique UNIQUE (matrix_version_id, skill_id),
    CONSTRAINT matrix_skills_version_position_unique UNIQUE (matrix_version_id, position) DEFERRABLE INITIALLY IMMEDIATE,
    CONSTRAINT matrix_skills_version_id_unique UNIQUE (matrix_version_id, id),
    CONSTRAINT matrix_skills_matrix_version_id_fkey FOREIGN KEY (matrix_version_id) REFERENCES matrix_versions (id) ON DELETE RESTRICT,
    CONSTRAINT matrix_skills_skill_id_fkey FOREIGN KEY (skill_id) REFERENCES skills (id) ON DELETE RESTRICT,
    CONSTRAINT matrix_skills_group_fkey FOREIGN KEY (matrix_version_id, group_id)
        REFERENCES competency_groups (matrix_version_id, id) ON DELETE RESTRICT
);

CREATE INDEX matrix_skills_skill_id_idx ON matrix_skills (skill_id);

CREATE TABLE level_requirements (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    matrix_version_id uuid NOT NULL,
    logical_id uuid NOT NULL,
    matrix_skill_id uuid NOT NULL,
    level_id uuid NOT NULL,
    description text NOT NULL,
    required boolean NOT NULL DEFAULT true,
    critical boolean NOT NULL DEFAULT false,
    weight double precision NOT NULL DEFAULT 1,
    CONSTRAINT level_requirements_description_not_empty CHECK (description <> ''),
    CONSTRAINT level_requirements_weight_range CHECK (weight >= 0 AND weight <= 1),
    CONSTRAINT level_requirements_version_logical_id_unique UNIQUE (matrix_version_id, logical_id),
    CONSTRAINT level_requirements_matrix_version_id_fkey FOREIGN KEY (matrix_version_id) REFERENCES matrix_versions (id) ON DELETE RESTRICT,
    CONSTRAINT level_requirements_matrix_skill_fkey FOREIGN KEY (matrix_version_id, matrix_skill_id)
        REFERENCES matrix_skills (matrix_version_id, id) ON DELETE RESTRICT,
    CONSTRAINT level_requirements_level_fkey FOREIGN KEY (matrix_version_id, level_id)
        REFERENCES levels (matrix_version_id, id) ON DELETE RESTRICT
);

CREATE INDEX level_requirements_matrix_skill_level_idx ON level_requirements (matrix_skill_id, level_id);

-- +goose Down

DROP TABLE level_requirements;
DROP TABLE matrix_skills;
DROP TABLE competency_groups;
DROP TABLE levels;
DROP TABLE matrix_versions;
DROP TABLE matrices;
