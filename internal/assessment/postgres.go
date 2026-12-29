package assessment

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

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

		if err := ensureNotSubmitted(ctx, tx, track.ID, period); err != nil {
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

// AttachEvidence links an owner's accepted or edited fact to an item of a draft assessment.
func (s *Repository) AttachEvidence(ctx context.Context, userID, trackID uuid.UUID, period Period, requirementID, evidenceID uuid.UUID) (Report, error) {
	var report Report
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		track, err := findTrack(ctx, tx, userID, trackID, true)
		if err != nil {
			return err
		}
		draftID, err := findDraftAssessment(ctx, tx, track.ID, period)
		if err != nil {
			return err
		}
		if err := requireDraftItem(ctx, tx, draftID, requirementID); err != nil {
			return err
		}
		var status string
		err = tx.QueryRow(ctx, `SELECT status FROM evidence WHERE id = $1 AND user_id = $2`, evidenceID, userID).Scan(&status)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrEvidenceNotFound
		}
		if err != nil {
			return err
		}
		if status != "accepted" && status != "edited" {
			return fmt.Errorf("%w: status is %s", ErrEvidenceNotUsable, status)
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO assessment_item_evidence (assessment_id, requirement_id, evidence_id)
			VALUES ($1, $2, $3)
			ON CONFLICT (assessment_id, requirement_id, evidence_id) DO NOTHING`,
			draftID, requirementID, evidenceID)
		if err != nil {
			return err
		}
		report, err = readReport(ctx, tx, track, period, false)
		return err
	})
	return report, err
}

// DetachEvidence removes a fact link from a draft assessment item without deleting the fact or changing its status.
func (s *Repository) DetachEvidence(ctx context.Context, userID, trackID uuid.UUID, period Period, requirementID, evidenceID uuid.UUID) (Report, error) {
	var report Report
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		track, err := findTrack(ctx, tx, userID, trackID, true)
		if err != nil {
			return err
		}
		draftID, err := findDraftAssessment(ctx, tx, track.ID, period)
		if err != nil {
			return err
		}
		if err := requireDraftItem(ctx, tx, draftID, requirementID); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			DELETE FROM assessment_item_evidence
			WHERE assessment_id = $1 AND requirement_id = $2 AND evidence_id = $3`,
			draftID, requirementID, evidenceID)
		if err != nil {
			return err
		}
		report, err = readReport(ctx, tx, track, period, false)
		return err
	})
	return report, err
}

// Submit freezes a draft assessment and pins each attached fact to an immutable revision snapshot.
func (s *Repository) Submit(ctx context.Context, userID, trackID uuid.UUID, period Period) (Report, error) {
	var report Report
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		track, err := findTrack(ctx, tx, userID, trackID, true)
		if err != nil {
			return err
		}
		draftID, err := findDraftAssessment(ctx, tx, track.ID, period)
		if err != nil {
			return err
		}
		var unassessed int
		if err := tx.QueryRow(ctx, `
			SELECT count(*) FROM assessment_items
			WHERE assessment_id = $1 AND status = 'unassessed'`, draftID).Scan(&unassessed); err != nil {
			return err
		}
		if unassessed > 0 {
			return fmt.Errorf("%w: %d unassessed items remain", ErrIncomplete, unassessed)
		}

		rows, err := tx.Query(ctx, `
			SELECT DISTINCT evidence_id FROM assessment_item_evidence
			WHERE assessment_id = $1 ORDER BY evidence_id`, draftID)
		if err != nil {
			return err
		}
		evidenceIDs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (uuid.UUID, error) {
			var id uuid.UUID
			err := row.Scan(&id)
			return id, err
		})
		if err != nil {
			return err
		}
		for _, evidenceID := range evidenceIDs {
			revID, err := snapshotEvidenceRevision(ctx, tx, evidenceID)
			if err != nil {
				return fmt.Errorf("snapshot evidence %s: %w", evidenceID, err)
			}
			if _, err := tx.Exec(ctx, `
				UPDATE assessment_item_evidence
				SET evidence_revision_id = $1
				WHERE assessment_id = $2 AND evidence_id = $3`,
				revID, draftID, evidenceID); err != nil {
				return err
			}
		}

		if _, err := tx.Exec(ctx, `
			UPDATE assessments
			SET status = 'submitted', submitted_at = CURRENT_TIMESTAMP
			WHERE id = $1`, draftID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO audit_logs (actor_user_id, action, entity_type, entity_id, changes)
			VALUES ($1, 'assessment.submit', 'assessment', $2, '{"status":{"from":"draft","to":"submitted"}}'::jsonb)`,
			userID, draftID); err != nil {
			return err
		}

		report, err = readReport(ctx, tx, track, period, false)
		return err
	})
	return report, err
}

func findDraftAssessment(ctx context.Context, tx pgx.Tx, trackID uuid.UUID, period Period) (uuid.UUID, error) {
	var id uuid.UUID
	var status string
	err := tx.QueryRow(ctx, `
		SELECT id, status FROM assessments
		WHERE user_matrix_id = $1 AND type = 'self' AND period_from = $2 AND period_to = $3
		  AND status IN ('draft', 'submitted')
		ORDER BY (status = 'draft') DESC, created_at DESC, id DESC LIMIT 1`,
		trackID, period.From, period.To).Scan(&id, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	if err != nil {
		return uuid.Nil, err
	}
	if status != "draft" {
		return uuid.Nil, ErrNotDraft
	}
	return id, nil
}

func ensureNotSubmitted(ctx context.Context, tx pgx.Tx, trackID uuid.UUID, period Period) error {
	_, err := findDraftAssessment(ctx, tx, trackID, period)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

func requireDraftItem(ctx context.Context, tx pgx.Tx, draftID, requirementID uuid.UUID) error {
	var exists bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM assessment_items
			WHERE assessment_id = $1 AND requirement_id = $2
		)`, draftID, requirementID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("%w: requirement does not belong to this draft", ErrInvalidItems)
	}
	return nil
}

type evidenceSnapshot struct {
	title       string
	description *string
	factTypeID  uuid.UUID
	periodFrom  time.Time
	periodTo    time.Time
	source      string
	sourceURL   *string
	status      string
	createdBy   uuid.UUID
}

func (a evidenceSnapshot) sameContent(b evidenceSnapshot) bool {
	return a.title == b.title &&
		equalOptString(a.description, b.description) &&
		a.factTypeID == b.factTypeID &&
		a.periodFrom.Equal(b.periodFrom) &&
		a.periodTo.Equal(b.periodTo) &&
		a.source == b.source &&
		equalOptString(a.sourceURL, b.sourceURL) &&
		a.status == b.status
}

func equalOptString(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func snapshotEvidenceRevision(ctx context.Context, tx pgx.Tx, evidenceID uuid.UUID) (uuid.UUID, error) {
	var cur evidenceSnapshot
	// Lock the evidence row exclusively so concurrent submits for the same fact
	// serialize revision numbering instead of racing on UNIQUE (evidence_id, revision).
	err := tx.QueryRow(ctx, `
		SELECT title, description, fact_type_id, period_from, period_to, source, source_url, status, created_by
		FROM evidence WHERE id = $1 FOR UPDATE`, evidenceID).Scan(
		&cur.title, &cur.description, &cur.factTypeID, &cur.periodFrom, &cur.periodTo,
		&cur.source, &cur.sourceURL, &cur.status, &cur.createdBy)
	if err != nil {
		return uuid.Nil, err
	}
	if cur.status != "accepted" && cur.status != "edited" {
		return uuid.Nil, fmt.Errorf("%w: status is %s", ErrEvidenceNotUsable, cur.status)
	}

	var prevID uuid.UUID
	var prevRevision int
	var prev evidenceSnapshot
	err = tx.QueryRow(ctx, `
		SELECT id, revision, title, description, fact_type_id, period_from, period_to, source, source_url, status
		FROM evidence_revisions
		WHERE evidence_id = $1
		ORDER BY revision DESC LIMIT 1`, evidenceID).Scan(
		&prevID, &prevRevision, &prev.title, &prev.description, &prev.factTypeID, &prev.periodFrom, &prev.periodTo,
		&prev.source, &prev.sourceURL, &prev.status)
	if err == nil {
		if cur.sameContent(prev) {
			return prevID, nil
		}
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, err
	}

	var newID uuid.UUID
	err = tx.QueryRow(ctx, `
		INSERT INTO evidence_revisions
			(evidence_id, revision, title, description, fact_type_id, period_from, period_to,
			 source, source_url, status, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING id`,
		evidenceID, prevRevision+1, cur.title, cur.description, cur.factTypeID, cur.periodFrom, cur.periodTo,
		cur.source, cur.sourceURL, cur.status, cur.createdBy).Scan(&newID)
	return newID, err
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
	} else if err := tx.QueryRow(ctx, `SELECT submitted_at FROM assessments WHERE id = $1`, report.ID).Scan(&report.SubmittedAt); err != nil {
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
			item := Item{Evidence: []ItemEvidence{}}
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
		item := Item{Evidence: []ItemEvidence{}}
		err := row.Scan(&item.RequirementID, &item.Score, &item.Comment, &item.Status, &item.NAReason, &item.Criterion,
			&item.GroupID, &item.GroupName, &item.SkillID, &item.SkillName, &item.LevelID)
		return item, err
	})
	if err != nil {
		return Report{}, err
	}
	if err := attachItemEvidence(ctx, tx, report.ID, report.Items); err != nil {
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

func attachItemEvidence(ctx context.Context, tx pgx.Tx, assessmentID uuid.UUID, items []Item) error {
	if len(items) == 0 {
		return nil
	}
	indexByReq := make(map[uuid.UUID]int, len(items))
	for i, item := range items {
		indexByReq[item.RequirementID] = i
	}
	rows, err := tx.Query(ctx, `
		SELECT aie.requirement_id, aie.evidence_id, aie.evidence_revision_id, er.revision,
		       COALESCE(er.title, e.title),
		       CASE WHEN er.id IS NOT NULL THEN er.description ELSE e.description END,
		       COALESCE(er.fact_type_id, e.fact_type_id),
		       COALESCE(er.period_from, e.period_from),
		       COALESCE(er.period_to, e.period_to),
		       COALESCE(er.source, e.source),
		       CASE WHEN er.id IS NOT NULL THEN er.source_url ELSE e.source_url END,
		       COALESCE(er.status, e.status)
		FROM assessment_item_evidence aie
		JOIN evidence e ON e.id = aie.evidence_id
		LEFT JOIN evidence_revisions er ON er.id = aie.evidence_revision_id
		WHERE aie.assessment_id = $1
		ORDER BY aie.attached_at, aie.evidence_id`, assessmentID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var reqID uuid.UUID
		var ev ItemEvidence
		var from, to time.Time
		if err := rows.Scan(&reqID, &ev.EvidenceID, &ev.RevisionID, &ev.Revision,
			&ev.Title, &ev.Description, &ev.FactTypeID, &from, &to,
			&ev.Source, &ev.SourceURL, &ev.Status); err != nil {
			return err
		}
		ev.PeriodFrom = from.Format("2006-01-02")
		ev.PeriodTo = to.Format("2006-01-02")
		if idx, ok := indexByReq[reqID]; ok {
			items[idx].Evidence = append(items[idx].Evidence, ev)
		}
	}
	return rows.Err()
}
