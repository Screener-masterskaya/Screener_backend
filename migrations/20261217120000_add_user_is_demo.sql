-- +goose Up

-- Признак сид-пользователей демо-данных (SCR-49). По нему переключение
-- демо-пользователя (#50) отличает демо-аккаунты от настоящих.
-- Отдельная миграция, а не правка 20261212120000_add_user_role_and_manager.sql:
-- уже применённые миграции не изменяются.
ALTER TABLE users
    ADD COLUMN is_demo boolean NOT NULL DEFAULT false;

-- +goose Down

ALTER TABLE users DROP COLUMN is_demo;
