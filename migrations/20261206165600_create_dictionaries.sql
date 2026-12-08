-- +goose Up

CREATE TABLE skill_categories (
     id uuid PRIMARY KEY DEFAULT uuidv7(),
     key text NOT NULL,
     name text NOT NULL,
     CONSTRAINT skill_categories_key_kebab CHECK (key ~ '^[a-z0-9]+(-[a-z0-9]+)*$'),
     CONSTRAINT skill_categories_key_unique UNIQUE (key),
     CONSTRAINT skill_categories_name_unique UNIQUE (name)
);

CREATE TABLE fact_types (
       id uuid PRIMARY KEY DEFAULT uuidv7(),
       key text NOT NULL,
       name text NOT NULL,
       CONSTRAINT fact_types_key_kebab CHECK (key ~ '^[a-z0-9]+(-[a-z0-9]+)*$'),
       CONSTRAINT fact_types_key_unique UNIQUE (key)
);

CREATE TABLE skills (
       id uuid PRIMARY KEY DEFAULT uuidv7(),
       key text NOT NULL,
       name text NOT NULL,
       description text NOT NULL DEFAULT '',
       category_id uuid NOT NULL,
       scope text NOT NULL,
       owner_user_id uuid,
       owner_organization_id uuid,
       active boolean NOT NULL,
       created_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
       updated_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
       CONSTRAINT skills_key_kebab CHECK (key ~ '^[a-z0-9]+(-[a-z0-9]+)*$'),
       CONSTRAINT skills_scope_check CHECK (scope IN ('system', 'organization', 'personal')),
       CONSTRAINT skills_scope_owner_check CHECK (
           (scope = 'system' AND owner_user_id IS NULL AND owner_organization_id IS NULL)
               OR (scope = 'personal' AND owner_user_id IS NOT NULL AND owner_organization_id IS NULL)
               OR (scope = 'organization' AND owner_user_id IS NULL AND owner_organization_id IS NOT NULL)
           ),
       CONSTRAINT skills_category_id_fkey FOREIGN KEY (category_id) REFERENCES skill_categories(id) ON DELETE RESTRICT,
       CONSTRAINT skills_owner_user_id_fkey FOREIGN KEY (owner_user_id) REFERENCES users(id) ON DELETE RESTRICT,
       CONSTRAINT skills_owner_organization_id_fkey FOREIGN KEY (owner_organization_id) REFERENCES organizations(id) ON DELETE RESTRICT
);

-- Деактивация не освобождает ключ, поэтому active не входит в условия индексов
CREATE UNIQUE INDEX skills_system_key_unique ON skills (key) WHERE scope = 'system';
CREATE UNIQUE INDEX skills_personal_owner_key_unique ON skills (owner_user_id, key) WHERE scope = 'personal';
CREATE UNIQUE INDEX skills_organization_owner_key_unique ON skills (owner_organization_id, key) WHERE scope = 'organization';
CREATE INDEX skills_category_id_idx ON skills (category_id);

-- +goose StatementBegin
CREATE FUNCTION prevent_skill_key_change()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    IF NEW.key IS DISTINCT FROM OLD.key THEN
        RAISE EXCEPTION 'skill key cannot be changed' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$$;
-- +goose StatementEnd

CREATE TRIGGER skills_key_immutable
BEFORE UPDATE OF key ON skills
FOR EACH ROW
EXECUTE FUNCTION prevent_skill_key_change();

CREATE TABLE evidence_signals (
     id uuid PRIMARY KEY DEFAULT uuidv7(),
     skill_id uuid NOT NULL,
     description text NOT NULL,
     CONSTRAINT evidence_signals_skill_id_fkey FOREIGN KEY (skill_id) REFERENCES skills(id) ON DELETE RESTRICT
);

CREATE UNIQUE INDEX evidence_signals_skill_description_unique
    ON evidence_signals (skill_id, md5(description));



-- +goose Down
DROP TABLE evidence_signals;
DROP TRIGGER skills_key_immutable ON skills;
DROP FUNCTION prevent_skill_key_change();
DROP TABLE skills;
DROP TABLE fact_types;
DROP TABLE skill_categories;


