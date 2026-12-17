-- +goose Up

-- Роль пользователя и связь с руководителем для демо-данных и командных отчётов.
-- manager_id — self-FK: сотрудник ссылается на руководителя, у руководителя NULL.
ALTER TABLE users
    ADD COLUMN role text NOT NULL DEFAULT 'employee',
    ADD COLUMN manager_id uuid REFERENCES users(id) ON DELETE RESTRICT;

ALTER TABLE users
    ADD CONSTRAINT users_role_check CHECK (role IN ('employee', 'manager')),
    ADD CONSTRAINT users_manager_not_self CHECK (manager_id IS NULL OR manager_id <> id);

CREATE INDEX users_manager_id_idx ON users(manager_id);

-- +goose Down

DROP INDEX users_manager_id_idx;
ALTER TABLE users
    DROP CONSTRAINT users_manager_not_self,
    DROP CONSTRAINT users_role_check,
    DROP COLUMN manager_id,
    DROP COLUMN role;
