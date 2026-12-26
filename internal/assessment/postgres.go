package assessment

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Repository struct {
	pool *pgxpool.Pool
}

func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

// CreateTrack pins a visible published version and its two level IDs to the owner.
func (s *Repository) CreateTrack(ctx context.Context, userID uuid.UUID, track Track) (Track, error) {
	if userID == uuid.Nil {
		return Track{}, ErrNotFound
	}
	err := s.pool.QueryRow(ctx, `
		INSERT INTO user_matrices (user_id, matrix_version_id, current_level_id, target_level_id)
		SELECT $1, v.id, current_level.id, target_level.id
		FROM matrix_versions v
		JOIN matrices m ON m.id = v.matrix_id
		JOIN levels current_level ON current_level.matrix_version_id = v.id AND current_level.id = $3
		JOIN levels target_level ON target_level.matrix_version_id = v.id AND target_level.id = $4
		WHERE v.id = $2 AND v.status = 'published' AND m.archived_at IS NULL
		  AND ((m.scope = 'system' AND m.visibility = 'public') OR m.owner_user_id = $1)
		RETURNING id`, userID, track.VersionID, track.CurrentLevelID, track.TargetLevelID).Scan(&track.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Track{}, ErrInvalidTrack
	}
	return track, err
}

func (s *Repository) ListTracks(ctx context.Context, userID uuid.UUID) ([]Track, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, matrix_version_id, current_level_id, target_level_id
		FROM user_matrices WHERE user_id = $1 AND status = 'active' ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanTrack)
}

func scanTrack(row pgx.CollectableRow) (Track, error) {
	var track Track
	err := row.Scan(&track.ID, &track.VersionID, &track.CurrentLevelID, &track.TargetLevelID)
	return track, err
}

func (s *Repository) Get(ctx context.Context, userID, trackID uuid.UUID, period Period) (Report, error) {
	return s.get(ctx, userID, trackID, period, false)
}

// GetForProfile also returns the target before the first save, without creating a draft.
func (s *Repository) GetForProfile(ctx context.Context, userID, trackID uuid.UUID, period Period) (Report, error) {
	return s.get(ctx, userID, trackID, period, true)
}

func (s *Repository) get(ctx context.Context, userID, trackID uuid.UUID, period Period, allowEmpty bool) (Report, error) {
	var report Report
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		track, err := findTrack(ctx, tx, userID, trackID, false)
		if err != nil {
			return err
		}
		report, err = readReport(ctx, tx, track, period, allowEmpty)
		return err
	})
	return report, err
}

// Save updates only the supplied answers. All changes to a draft are atomic.
func (s *Repository) Save(ctx context.Context, userID, trackID uuid.UUID, period Period, answers []Answer) (Report, error) {
	var report Report
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// Serialize edits and initial creation for this track.
		track, err := findTrack(ctx, tx, userID, trackID, true)
		if err != nil {
			return err
		}
		var maxLevel int
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM levels WHERE matrix_version_id = $1", track.VersionID).Scan(&maxLevel); err != nil {
			return err
		}
		if err := validateAnswers(answers, maxLevel); err != nil {
			return err
		}

		draftID, err := getOrCreateDraft(ctx, tx, track, userID, period)
		if err != nil {
			return err
		}
		for _, answer := range answers {
			result, err := tx.Exec(ctx, `
				UPDATE assessment_items
				SET score = $3, comment = $4, na_reason = NULLIF($5, ''),
					scored_at = CASE
						WHEN $3::integer IS NULL THEN NULL
						WHEN score IS DISTINCT FROM $3 THEN statement_timestamp()
						ELSE scored_at
					END
				WHERE assessment_id = $1 AND requirement_id = $2`,
				draftID, answer.RequirementID, answer.Score, answer.Comment, strings.TrimSpace(answer.NAReason))
			if err != nil {
				return err
			}
			if result.RowsAffected() == 0 {
				return fmt.Errorf("%w: requirement does not belong to this draft", ErrInvalidItems)
			}
		}

		report, err = readReport(ctx, tx, track, period, false)
		return err
	})
	return report, err
}

func findTrack(ctx context.Context, tx pgx.Tx, userID, trackID uuid.UUID, lock bool) (Track, error) {
	query := `
		SELECT id, matrix_version_id, current_level_id, target_level_id
		FROM user_matrices WHERE id = $1 AND user_id = $2`
	if lock {
		query += " AND status = 'active' FOR UPDATE"
	}
	var track Track
	err := tx.QueryRow(ctx, query, trackID, userID).
		Scan(&track.ID, &track.VersionID, &track.CurrentLevelID, &track.TargetLevelID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Track{}, ErrNotFound
	}
	return track, err
}

func getOrCreateDraft(ctx context.Context, tx pgx.Tx, track Track, userID uuid.UUID, period Period) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `
		SELECT id FROM assessments WHERE user_matrix_id = $1 AND type = 'self'
		AND period_from = $2 AND period_to = $3 AND status = 'draft'`,
		track.ID, period.From, period.To).Scan(&id)
	if !errors.Is(err, pgx.ErrNoRows) {
		return id, err
	}
	err = tx.QueryRow(ctx, `
		INSERT INTO assessments (user_matrix_id, matrix_version_id, created_by, period_from, period_to)
		VALUES ($1, $2, $3, $4, $5) RETURNING id`,
		track.ID, track.VersionID, userID, period.From, period.To).Scan(&id)
	if err != nil {
		return uuid.Nil, err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO assessment_items (assessment_id, matrix_version_id, requirement_id, criterion_text)
		SELECT $1, r.matrix_version_id, r.id, r.description
		FROM level_requirements r
		JOIN matrix_skills ms ON ms.matrix_version_id = r.matrix_version_id AND ms.id = r.matrix_skill_id
		WHERE r.matrix_version_id = $2 AND ms.active`, id, track.VersionID)
	return id, err
}

// selectedAssessment keeps the report, profile and readiness on the same snapshot.
func selectedAssessment(ctx context.Context, tx pgx.Tx, trackID uuid.UUID, period Period) pgx.Row {
	return tx.QueryRow(ctx, `
		SELECT id, type, status FROM assessments
		WHERE user_matrix_id = $1 AND type = 'self' AND period_from = $2 AND period_to = $3
		  AND status IN ('draft', 'submitted')
		ORDER BY (status = 'draft') DESC, created_at DESC, id DESC LIMIT 1`, trackID, period.From, period.To)
}

func readReport(ctx context.Context, tx pgx.Tx, track Track, period Period, allowEmpty bool) (Report, error) {
	report := Report{Track: track, PeriodFrom: period.From.Format("2006-01-02"), PeriodTo: period.To.Format("2006-01-02")}
	err := selectedAssessment(ctx, tx, track.ID, period).Scan(&report.ID, &report.Type, &report.Status)
	missing := errors.Is(err, pgx.ErrNoRows)
	if missing {
		if !allowEmpty {
			return Report{}, ErrNotFound
		}
	} else if err != nil {
		return Report{}, err
	}
	rows, err := tx.Query(ctx, `
		SELECT id, key, name, row_number() OVER (ORDER BY position)
		FROM levels WHERE matrix_version_id = $1 ORDER BY position`, track.VersionID)
	if err != nil {
		return Report{}, err
	}
	report.Levels, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (Level, error) {
		var level Level
		err := row.Scan(&level.ID, &level.Key, &level.Name, &level.Score)
		return level, err
	})
	if err != nil {
		return Report{}, err
	}
	report.MaxLevel = len(report.Levels)

	if missing {
		// Mirror the active requirements copied into a new draft by getOrCreateDraft.
		rows, err = tx.Query(ctx, `
			SELECT r.id, r.level_id, g.id, g.name
			FROM level_requirements r
			JOIN matrix_skills ms ON ms.matrix_version_id = r.matrix_version_id AND ms.id = r.matrix_skill_id
			JOIN competency_groups g ON g.matrix_version_id = ms.matrix_version_id AND g.id = ms.group_id
			WHERE r.matrix_version_id = $1 AND ms.active
			ORDER BY g.position, ms.position, r.id`, track.VersionID)
		if err != nil {
			return Report{}, err
		}
		report.Items, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (Item, error) {
			var item Item
			err := row.Scan(&item.RequirementID, &item.LevelID, &item.GroupID, &item.GroupName)
			return item, err
		})
		report.Total = len(report.Items)
		return report, err
	}

	rows, err = tx.Query(ctx, `
		SELECT ai.requirement_id, ai.score, ai.comment, ai.status, COALESCE(ai.na_reason, ''), ai.criterion_text,
		       g.id, g.name, s.id, s.name, l.id
		FROM assessment_items ai
		JOIN level_requirements r ON r.matrix_version_id = ai.matrix_version_id AND r.id = ai.requirement_id
		JOIN matrix_skills ms ON ms.matrix_version_id = r.matrix_version_id AND ms.id = r.matrix_skill_id
		JOIN competency_groups g ON g.matrix_version_id = ms.matrix_version_id AND g.id = ms.group_id
		JOIN skills s ON s.id = ms.skill_id
		JOIN levels l ON l.matrix_version_id = r.matrix_version_id AND l.id = r.level_id
		WHERE ai.assessment_id = $1
		ORDER BY g.position, ms.position, l.position, ai.requirement_id`, report.ID)
	if err != nil {
		return Report{}, err
	}
	report.Items, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (Item, error) {
		var item Item
		err := row.Scan(&item.RequirementID, &item.Score, &item.Comment, &item.Status, &item.NAReason, &item.Criterion,
			&item.GroupID, &item.GroupName, &item.SkillID, &item.SkillName, &item.LevelID)
		return item, err
	})
	if err != nil {
		return Report{}, err
	}
	report.Total = len(report.Items)
	for _, item := range report.Items {
		if item.Status != ItemUnassessed {
			report.Answered++
		}
	}
	return report, nil
}
