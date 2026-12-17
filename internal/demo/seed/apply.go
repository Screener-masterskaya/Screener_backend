package seed

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// ErrNoPublishedVersion означает, что у системной матрицы нет опубликованной
// версии: демо-seed запускают после seed словарей и шаблонов матриц (#34).
var ErrNoPublishedVersion = errors.New("matrix has no published version; run the base seed first")

// Level — уровень опубликованной версии матрицы.
type Level struct {
	ID       uuid.UUID
	Key      string
	Position int
}

// Version — опубликованная версия системной матрицы с её уровнями.
type Version struct {
	ID     uuid.UUID
	Levels []Level
}

// Requirement — требование уровня, попадающее в assessment_item.
type Requirement struct {
	ID            uuid.UUID
	Description   string
	LevelPosition int // 1..N по порядку уровней матрицы
}

// Item — строка assessment_items; Score nil означает "без оценки".
type Item struct {
	RequirementID uuid.UUID
	Criterion     string
	Score         *int
}

// Store выполняет все записи демо-данных в одной транзакции.
type Store interface {
	WithinTransaction(ctx context.Context, fn func(Writer) error) error
}

// Writer читает и пишет демо-данные внутри транзакции Store.
type Writer interface {
	// UpsertUser создаёт пользователя с ID UserID(u.Key) или обновляет
	// display_name/role/manager_id существующего. ID никогда не меняется.
	UpsertUser(ctx context.Context, u User) error
	// PublishedVersion возвращает опубликованную версию системной матрицы
	// или ErrNoPublishedVersion.
	PublishedVersion(ctx context.Context, matrixKey string) (Version, error)
	// EnsureTrack создаёт трек с заданным ID; существующий не изменяется.
	// Возвращает matrix_version_id, за которой трек закреплён фактически:
	// у существующего трека это может быть прошлая версия шаблона, а не текущая
	// опубликованная. Assessment и оценки создаются именно для неё, иначе
	// составной FK (matrix_version_id, user_matrix_id) не сойдётся.
	EnsureTrack(ctx context.Context, trackID, userID, versionID, currentLevelID, targetLevelID uuid.UUID) (uuid.UUID, error)
	// CreateAssessment создаёт draft self-assessment с заданным ID и
	// возвращает true. Если assessment уже существует, возвращает false
	// и ничего не меняет: повторный seed не дублирует отчёты и не затирает оценки.
	CreateAssessment(ctx context.Context, id, trackID, versionID, createdBy uuid.UUID, from, to time.Time) (bool, error)
	// Requirements возвращает требования активных навыков версии в порядке
	// групп, навыков и уровней, как в отчёте по навыкам.
	Requirements(ctx context.Context, versionID uuid.UUID) ([]Requirement, error)
	// InsertItems добавляет строки assessment_items, не перезаписывая существующие.
	InsertItems(ctx context.Context, assessmentID, versionID uuid.UUID, items []Item) error
}

// Apply загружает демо-пользователей, их треки и заполненный self-assessment
// demo-dev в одной транзакции. Повторный запуск не меняет ID, не создаёт дублей
// и не перезаписывает оценки.
func Apply(ctx context.Context, store Store) error {
	period := DemoPeriod(time.Now())
	return store.WithinTransaction(ctx, func(w Writer) error {
		for _, u := range users {
			if err := w.UpsertUser(ctx, u); err != nil {
				return fmt.Errorf("user %q: %w", u.Key, err)
			}
		}

		for _, track := range tracks {
			if err := applyTrack(ctx, w, track, period); err != nil {
				return fmt.Errorf("track %q/%q: %w", track.UserKey, track.MatrixKey, err)
			}
		}
		return nil
	})
}

func applyTrack(ctx context.Context, w Writer, track Track, period Period) error {
	version, err := w.PublishedVersion(ctx, track.MatrixKey)
	if err != nil {
		return err
	}

	current, err := findLevel(version.Levels, track.CurrentLevelKey)
	if err != nil {
		return err
	}
	target, err := findLevel(version.Levels, track.TargetLevelKey)
	if err != nil {
		return err
	}

	userID := UserID(track.UserKey)
	trackID := TrackID(track.UserKey, track.MatrixKey)
	trackVersionID, err := w.EnsureTrack(ctx, trackID, userID, version.ID, current, target)
	if err != nil {
		return err
	}
	if !track.WithAssessment {
		return nil
	}

	assessmentID := AssessmentID(track.UserKey, track.MatrixKey, period.From, period.To)
	created, err := w.CreateAssessment(ctx, assessmentID, trackID, trackVersionID, userID, period.From, period.To)
	if err != nil || !created {
		// Assessment за этот период уже был (сидированный или созданный через API):
		// оценки и ID остаются как есть.
		return err
	}

	requirements, err := w.Requirements(ctx, trackVersionID)
	if err != nil {
		return err
	}
	if len(requirements) == 0 {
		return fmt.Errorf("version %s has no requirements", trackVersionID)
	}
	return w.InsertItems(ctx, assessmentID, trackVersionID,
		planItems(requirements, levelPosition(version.Levels, track.CurrentLevelKey), levelPosition(version.Levels, track.TargetLevelKey)))
}

func findLevel(levels []Level, key string) (uuid.UUID, error) {
	for _, l := range levels {
		if l.Key == key {
			return l.ID, nil
		}
	}
	return uuid.Nil, fmt.Errorf("level %q not found in published version", key)
}

func levelPosition(levels []Level, key string) int {
	for _, l := range levels {
		if l.Key == key {
			return l.Position
		}
	}
	return 0
}

// planItems заполняет 65% требований (13 из каждых 20 по порядку отчёта) так,
// чтобы демо показывало реальные разрывы:
//   - уровни до текущего включительно — оценки на уровне или чуть ниже;
//   - целевой уровень — оценки 1-2, то есть ниже target у всех навыков;
//   - уровни выше цели — в основном 0, изредка 1.
//
// Оценки детерминированы позицией требования, поэтому повторный прогон на пустой
// базе даёт ту же картину, а оценки никогда не все максимальные и не все нулевые.
func planItems(requirements []Requirement, currentPosition, targetPosition int) []Item {
	items := make([]Item, len(requirements))
	for i, r := range requirements {
		items[i] = Item{RequirementID: r.ID, Criterion: r.Description}
		if i%20 >= 13 {
			continue // 35% требований остаются без оценки
		}
		score := scoreFor(i, r.LevelPosition, currentPosition, targetPosition)
		items[i].Score = &score
	}
	return items
}

func scoreFor(index, levelPosition, currentPosition, targetPosition int) int {
	switch {
	case levelPosition <= currentPosition:
		// Каждый четвёртый ответ чуть ниже уровня, чтобы не было "всё на максимум".
		if index%4 == 3 && levelPosition > 1 {
			return levelPosition - 1
		}
		return levelPosition
	case levelPosition == targetPosition:
		return 1 + index%2
	default:
		if index%7 == 0 {
			return 1
		}
		return 0
	}
}
