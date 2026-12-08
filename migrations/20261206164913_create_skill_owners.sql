-- +goose Up

-- Базовые таблицы владельцев по ER-модели без авторизации и управления членством
CREATE TABLE users (
      id uuid PRIMARY KEY DEFAULT uuidv7(),
      display_name text NOT NULL,
      created_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE organizations (
      id uuid PRIMARY KEY DEFAULT uuidv7(),
      name text NOT NULL,
      created_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP
);

-- +goose Down

DROP TABLE organizations;
DROP TABLE users;

