-- +goose Up

-- Evidence и связи с навыками и требованиями (#59) по ER-модели (docs/design/er-model.md)
-- и жизненному циклу (docs/design/evidence-assessment-lifecycle.md, § 1-3).

-- Журнал аудита (ER-модель, AuditLog). Пока в него пишут переходы статусов Evidence;
-- api_token_id добавится вместе с таблицей токенов.
CREATE TABLE audit_logs (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    occurred_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    actor_user_id uuid,
    action text NOT NULL,
    entity_type text NOT NULL,
    entity_id uuid NOT NULL,
    changes jsonb NOT NULL DEFAULT '{}'::jsonb,
    reason text,
    CONSTRAINT audit_logs_action_not_empty CHECK (action <> ''),
    CONSTRAINT audit_logs_entity_type_not_empty CHECK (entity_type <> ''),
    CONSTRAINT audit_logs_actor_user_id_fkey FOREIGN KEY (actor_user_id) REFERENCES users (id) ON DELETE RESTRICT
);

CREATE INDEX audit_logs_entity_idx ON audit_logs (entity_type, entity_id, occurred_at);

CREATE TABLE evidence (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    user_id uuid NOT NULL,
    created_by uuid NOT NULL,
    title text NOT NULL,
    description text NOT NULL DEFAULT '',
    fact_type_id uuid NOT NULL,
    period_from date NOT NULL,
    period_to date NOT NULL,
    source text NOT NULL,
    source_url text,
    external_id text,
    status text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT evidence_title_not_empty CHECK (title <> ''),
    CONSTRAINT evidence_period_check CHECK (period_from <= period_to),
    -- Источники из ТЗ, п. 16
    CONSTRAINT evidence_source_check CHECK (
        source IN ('manual', 'github', 'gitlab', 'jira', 'confluence', 'linear', 'ai_import', 'api', 'other')
    ),
    CONSTRAINT evidence_external_id_not_empty CHECK (external_id IS NULL OR external_id <> ''),
    CONSTRAINT evidence_status_check CHECK (status IN ('suggested', 'accepted', 'edited', 'rejected')),
    CONSTRAINT evidence_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE RESTRICT,
    CONSTRAINT evidence_created_by_fkey FOREIGN KEY (created_by) REFERENCES users (id) ON DELETE RESTRICT,
    CONSTRAINT evidence_fact_type_id_fkey FOREIGN KEY (fact_type_id) REFERENCES fact_types (id) ON DELETE RESTRICT
);

-- Источник входит в канонический external_id (<source>:<id>), поэтому ключ без source
-- (api-conventions.md, § 4; ER-модель, Evidence)
CREATE UNIQUE INDEX evidence_user_external_id_unique ON evidence (user_id, external_id) WHERE external_id IS NOT NULL;
CREATE INDEX evidence_user_created_idx ON evidence (user_id, created_at DESC, id DESC);

-- Связь факта с навыком справочника. confidence заполняет только агент, у ручной связи NULL.
CREATE TABLE evidence_skill (
    evidence_id uuid NOT NULL,
    skill_id uuid NOT NULL,
    reason text NOT NULL,
    confidence double precision,
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT evidence_skill_pkey PRIMARY KEY (evidence_id, skill_id),
    CONSTRAINT evidence_skill_reason_not_empty CHECK (reason <> ''),
    CONSTRAINT evidence_skill_confidence_range CHECK (confidence IS NULL OR (confidence >= 0 AND confidence <= 1)),
    CONSTRAINT evidence_skill_evidence_id_fkey FOREIGN KEY (evidence_id) REFERENCES evidence (id) ON DELETE RESTRICT,
    -- Навык с доказательствами не удаляется: факты не теряются
    CONSTRAINT evidence_skill_skill_id_fkey FOREIGN KEY (skill_id) REFERENCES skills (id) ON DELETE RESTRICT,
    CONSTRAINT evidence_skill_created_by_fkey FOREIGN KEY (created_by) REFERENCES users (id) ON DELETE RESTRICT
);

CREATE INDEX evidence_skill_skill_id_idx ON evidence_skill (skill_id);

-- Связь факта с требованием конкретной версии в треке пользователя. Трек, версия и текст
-- критерия фиксируются (lifecycle, § 2). skill_id - навык требования, по нему работает фильтр.
CREATE TABLE evidence_requirement (
    evidence_id uuid NOT NULL,
    requirement_id uuid NOT NULL,
    matrix_version_id uuid NOT NULL,
    user_matrix_id uuid NOT NULL,
    skill_id uuid NOT NULL,
    criterion_text text NOT NULL,
    reason text NOT NULL,
    confidence double precision,
    created_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT evidence_requirement_pkey PRIMARY KEY (evidence_id, requirement_id),
    CONSTRAINT evidence_requirement_criterion_not_empty CHECK (criterion_text <> ''),
    CONSTRAINT evidence_requirement_reason_not_empty CHECK (reason <> ''),
    CONSTRAINT evidence_requirement_confidence_range CHECK (confidence IS NULL OR (confidence >= 0 AND confidence <= 1)),
    CONSTRAINT evidence_requirement_evidence_id_fkey FOREIGN KEY (evidence_id) REFERENCES evidence (id) ON DELETE RESTRICT,
    -- Требование и трек принадлежат одной версии матрицы (составные FK, как в ER-модели)
    CONSTRAINT evidence_requirement_requirement_fkey FOREIGN KEY (matrix_version_id, requirement_id)
        REFERENCES level_requirements (matrix_version_id, id) ON DELETE RESTRICT,
    CONSTRAINT evidence_requirement_track_fkey FOREIGN KEY (matrix_version_id, user_matrix_id)
        REFERENCES user_matrices (matrix_version_id, id) ON DELETE RESTRICT,
    CONSTRAINT evidence_requirement_skill_id_fkey FOREIGN KEY (skill_id) REFERENCES skills (id) ON DELETE RESTRICT,
    CONSTRAINT evidence_requirement_created_by_fkey FOREIGN KEY (created_by) REFERENCES users (id) ON DELETE RESTRICT
);

CREATE INDEX evidence_requirement_skill_id_idx ON evidence_requirement (skill_id);
CREATE INDEX evidence_requirement_requirement_idx ON evidence_requirement (matrix_version_id, requirement_id);

-- +goose Down

DROP TABLE evidence_requirement;
DROP TABLE evidence_skill;
DROP TABLE evidence;
DROP TABLE audit_logs;
