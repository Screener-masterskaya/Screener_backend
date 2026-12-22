package demosession

import (
	"context"
	"crypto/sha256"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresStore persists hashed session tokens and their owners.
type PostgresStore struct {
	pool *pgxpool.Pool
}

func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore {
	return &PostgresStore{pool: pool}
}

func (s *PostgresStore) FindUser(ctx context.Context, hash [sha256.Size]byte) (uuid.UUID, error) {
	var userID uuid.UUID
	err := s.pool.QueryRow(ctx, `
		SELECT users.id
		FROM demo_sessions
		JOIN users ON users.id = demo_sessions.user_id
		WHERE token_hash = $1 AND expires_at > CURRENT_TIMESTAMP AND users.is_demo`,
		hash[:],
	).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrSessionNotFound
	}
	return userID, err
}

func (s *PostgresStore) CreateUser(ctx context.Context, hash [sha256.Size]byte, expiresAt time.Time) (uuid.UUID, error) {
	var userID uuid.UUID
	// Both inserts succeed together or roll back as a single statement.
	err := s.pool.QueryRow(ctx, `
		WITH new_user AS (
			INSERT INTO users (display_name, is_demo)
			VALUES ('demo-' || nextval('demo_user_number_seq'), true)
			RETURNING id
		)
		INSERT INTO demo_sessions (token_hash, user_id, expires_at)
		SELECT $1, id, $2 FROM new_user
		RETURNING user_id`, hash[:], expiresAt,
	).Scan(&userID)
	return userID, err
}

func (s *PostgresStore) CreateSessionForUser(ctx context.Context, userID uuid.UUID, hash [sha256.Size]byte, expiresAt time.Time) error {
	result, err := s.pool.Exec(ctx, `
		INSERT INTO demo_sessions (token_hash, user_id, expires_at)
		SELECT $1, id, $2
		FROM users
		WHERE id = $3 AND is_demo = true `,
		hash[:], expiresAt, userID)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return ErrDemoUserNotFound
	}
	return nil
}
