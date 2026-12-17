package seed

import (
	"context"
	"errors"
	"fmt"
	"time"

	matrixseed "github.com/Screener-masterskaya/Screener_backend/internal/matrix/seed"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresStore загружает демо-данные в мигрированную базу.
//
// CreateAssessment и Requirements осознанно повторяют логику assessment-репозитория
// (getOrCreateDraft и readReport в internal/assessment/postgres.go): репозиторий
// генерирует случайные ID, а seed'у нужны детерминированные, поэтому запись прямая.
// При изменении схемы отчёта по навыкам править оба места синхронно.
type PostgresStore struct {
	Pool *pgxpool.Pool
}

// WithinTransaction выполняет fn в одной транзакции и откатывает её при ошибке.
func (s PostgresStore) WithinTransaction(ctx context.Context, fn func(Writer) error) error {
	return pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		return fn(postgresWriter{tx: tx})
	})
}

type postgresWriter struct {
	tx pgx.Tx
}

// UpsertUser создаёт пользователя со стабильным ID или обновляет его атрибуты.
// manager_id ссылается на детерминированный ID руководителя: руководитель
// вставляется первым в users, поэтому self-FK всегда разрешается.
func (w postgresWriter) UpsertUser(ctx context.Context, u User) error {
	var managerID *uuid.UUID
	if u.ManagerKey != "" {
		id := UserID(u.ManagerKey)
		managerID = &id
	}
	_, err := w.tx.Exec(ctx, `
		INSERT INTO users (id, display_name, role, manager_id, is_demo)
		VALUES ($1, $2, $3, $4, true)
		ON CONFLICT (id) DO UPDATE
		SET display_name = EXCLUDED.display_name,
		    role = EXCLUDED.role,
		    manager_id = EXCLUDED.manager_id,
		    is_demo = EXCLUDED.is_demo`,
		UserID(u.Key), u.DisplayName, u.Role, managerID)
	return err
}

// PublishedVersion находит опубликованную версию системной матрицы по её
// детерминированному ID из пакета матриц-шаблонов.
func (w postgresWriter) PublishedVersion(ctx context.Context, matrixKey string) (Version, error) {
	var version Version
	err := w.tx.QueryRow(ctx, `
		SELECT id FROM matrix_versions WHERE matrix_id = $1 AND status = 'published'`,
		matrixseed.MatrixID(matrixKey)).Scan(&version.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Version{}, fmt.Errorf("%w: %s", ErrNoPublishedVersion, matrixKey)
	}
	if err != nil {
		return Version{}, err
	}

	rows, err := w.tx.Query(ctx, `
		SELECT id, key, position FROM levels WHERE matrix_version_id = $1 ORDER BY position`, version.ID)
	if err != nil {
		return Version{}, err
	}
	version.Levels, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (Level, error) {
		var l Level
		err := row.Scan(&l.ID, &l.Key, &l.Position)
		return l, err
	})
	return version, err
}

// EnsureTrack создаёт трек; существующий трек с тем же ID не изменяется.
// Возвращает matrix_version_id трека: у существующего трека она может быть
// старше текущей опубликованной версии шаблона.
func (w postgresWriter) EnsureTrack(ctx context.Context, trackID, userID, versionID, currentLevelID, targetLevelID uuid.UUID) (uuid.UUID, error) {
	var trackVersionID uuid.UUID
	err := w.tx.QueryRow(ctx, `
		INSERT INTO user_matrices (id, user_id, matrix_version_id, current_level_id, target_level_id)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (id) DO NOTHING
		RETURNING matrix_version_id`,
		trackID, userID, versionID, currentLevelID, targetLevelID).Scan(&trackVersionID)
	if err == nil {
		return trackVersionID, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, err
	}
	// Трек уже существовал: читаем версию, за которой он закреплён.
	err = w.tx.QueryRow(ctx, `SELECT matrix_version_id FROM user_matrices WHERE id = $1`, trackID).Scan(&trackVersionID)
	return trackVersionID, err
}

// CreateAssessment вставляет draft self-assessment и сообщает, была ли вставка.
// ON CONFLICT без цели покрывает и наш детерминированный id, и частичный
// уникальный индекс assessments_one_draft_per_period: если черновик за этот
// период уже создан через API, seed просто пропускает вставку, а не падает.
// Существующий assessment (любого статуса) не трогаем.
func (w postgresWriter) CreateAssessment(ctx context.Context, id, trackID, versionID, createdBy uuid.UUID, from, to time.Time) (bool, error) {
	var inserted uuid.UUID
	err := w.tx.QueryRow(ctx, `
		INSERT INTO assessments (id, user_matrix_id, matrix_version_id, created_by, type, period_from, period_to, status)
		VALUES ($1, $2, $3, $4, 'self', $5, $6, 'draft')
		ON CONFLICT DO NOTHING
		RETURNING id`, id, trackID, versionID, createdBy, from, to).Scan(&inserted)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// Requirements читает требования активных навыков версии в порядке отчёта
// по навыкам: группы, навыки, уровни. Детерминированный хвост ORDER BY по id
// делает порядок повторяемым между запусками на одной базе.
func (w postgresWriter) Requirements(ctx context.Context, versionID uuid.UUID) ([]Requirement, error) {
	rows, err := w.tx.Query(ctx, `
		SELECT r.id, r.description, l.position
		FROM level_requirements r
		JOIN matrix_skills ms ON ms.matrix_version_id = r.matrix_version_id AND ms.id = r.matrix_skill_id
		JOIN competency_groups g ON g.matrix_version_id = ms.matrix_version_id AND g.id = ms.group_id
		JOIN levels l ON l.matrix_version_id = r.matrix_version_id AND l.id = r.level_id
		WHERE r.matrix_version_id = $1 AND ms.active
		ORDER BY g.position, ms.position, l.position, r.id`, versionID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Requirement, error) {
		var r Requirement
		err := row.Scan(&r.ID, &r.Description, &r.LevelPosition)
		return r, err
	})
}

// InsertItems добавляет оценки; существующие строки не перезаписываются,
// чтобы повторный seed не затирал правки пользователя.
func (w postgresWriter) InsertItems(ctx context.Context, assessmentID, versionID uuid.UUID, items []Item) error {
	for _, item := range items {
		_, err := w.tx.Exec(ctx, `
			INSERT INTO assessment_items (assessment_id, matrix_version_id, requirement_id, criterion_text, score)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (assessment_id, requirement_id) DO NOTHING`,
			assessmentID, versionID, item.RequirementID, item.Criterion, item.Score)
		if err != nil {
			return fmt.Errorf("insert item %s: %w", item.RequirementID, err)
		}
	}
	return nil
}

// Проверка на этапе компиляции, что writer реализует интерфейс.
var _ Writer = postgresWriter{}
