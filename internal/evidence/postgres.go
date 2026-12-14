package evidence

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultLimit = 50
	maxLimit     = 200 // api-conventions.md, § 2

	entityType = "evidence"
)

// Repository stores facts. Every method is scoped to the owner userID: a fact of
// another user behaves as missing. The owner is also the actor in the audit log.
type Repository struct {
	pool *pgxpool.Pool
}

// NewRepository returns a repository on the migrated database.
func NewRepository(pool *pgxpool.Pool) *Repository {
	return &Repository{pool: pool}
}

// querier is satisfied by both the pool and a transaction.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Create stores a fact made by its owner. A manual fact is accepted at once
// (lifecycle, § 1). If a fact with the same external_id already exists, it is
// returned unchanged with created == false: a repeat never creates a second fact
// and never brings a rejected one back.
func (r *Repository) Create(ctx context.Context, userID uuid.UUID, in NewEvidence) (Evidence, bool, error) {
	if userID == uuid.Nil {
		return Evidence{}, false, ErrNotFound
	}
	if err := in.validateManual(); err != nil {
		return Evidence{}, false, err
	}
	source := in.Source
	if source == "" {
		source = SourceManual
	}

	var ev Evidence
	var created bool
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		var id uuid.UUID
		err := tx.QueryRow(ctx, `
			INSERT INTO evidence
				(user_id, created_by, title, description, fact_type_id, period_from, period_to,
				 source, source_url, external_id, status)
			VALUES ($1, $1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
			ON CONFLICT (user_id, external_id) WHERE external_id IS NOT NULL DO NOTHING
			RETURNING id`,
			userID, in.Title, in.Description, in.FactTypeID, in.PeriodFrom, in.PeriodTo,
			source, in.SourceURL, in.ExternalID, StatusAccepted).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			// The same external_id is already stored: return it as is.
			ev, err = loadByExternalID(ctx, tx, userID, *in.ExternalID)
			return err
		}
		if err != nil {
			return mapError(err)
		}

		created = true
		if err := insertLinks(ctx, tx, userID, id, in.Links); err != nil {
			return err
		}
		if err := writeAudit(ctx, tx, userID, "evidence.create", id,
			map[string]change{"status": {From: nil, To: StatusAccepted}}, nil); err != nil {
			return err
		}
		ev, err = load(ctx, tx, userID, id, false)
		return err
	})
	if err != nil {
		return Evidence{}, false, err
	}
	return ev, created, nil
}

// Get returns one fact of the owner with its links.
func (r *Repository) Get(ctx context.Context, userID, id uuid.UUID) (Evidence, error) {
	return load(ctx, r.pool, userID, id, false)
}

// Cursor points after the last fact of a page; facts are ordered newest first.
type Cursor struct {
	CreatedAt time.Time
	ID        uuid.UUID
}

// Filter narrows List.
type Filter struct {
	// SkillID keeps facts linked to the skill directly or through a requirement of it.
	SkillID *uuid.UUID
	Limit   int // default 50, capped at 200
	After   *Cursor
}

// Page is one page of facts. Next is nil on the last page.
type Page struct {
	Items []Evidence
	Next  *Cursor
}

// List returns the owner's facts, newest first, with keyset pagination.
func (r *Repository) List(ctx context.Context, userID uuid.UUID, f Filter) (Page, error) {
	limit := f.Limit
	switch {
	case limit <= 0:
		limit = defaultLimit
	case limit > maxLimit:
		limit = maxLimit
	}

	var afterAt *time.Time
	var afterID *uuid.UUID
	if f.After != nil {
		afterAt, afterID = &f.After.CreatedAt, &f.After.ID
	}

	rows, err := r.pool.Query(ctx, `
		SELECT `+columns+`
		FROM evidence e
		WHERE e.user_id = $1
		  AND ($2::uuid IS NULL
		       OR EXISTS (SELECT 1 FROM evidence_skill es WHERE es.evidence_id = e.id AND es.skill_id = $2)
		       OR EXISTS (SELECT 1 FROM evidence_requirement er WHERE er.evidence_id = e.id AND er.skill_id = $2))
		  AND ($3::timestamptz IS NULL OR (e.created_at, e.id) < ($3, $4::uuid))
		ORDER BY e.created_at DESC, e.id DESC
		LIMIT $5`, userID, f.SkillID, afterAt, afterID, limit+1)
	if err != nil {
		return Page{}, err
	}
	items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Evidence, error) { return scan(row) })
	if err != nil {
		return Page{}, err
	}

	var page Page
	if len(items) > limit {
		items = items[:limit]
		last := items[limit-1]
		page.Next = &Cursor{CreatedAt: last.CreatedAt, ID: last.ID}
	}
	if err := attachLinks(ctx, r.pool, items); err != nil {
		return Page{}, err
	}
	page.Items = items
	return page, nil
}

// Accept accepts a suggested fact as is.
func (r *Repository) Accept(ctx context.Context, userID, id uuid.UUID) (Evidence, error) {
	return r.transition(ctx, userID, id, ActionAccept, nil, nil)
}

// Edit changes a fact. On a suggested fact it means "accept with changes".
// user_id, source and external_id never change (lifecycle, § 2).
func (r *Repository) Edit(ctx context.Context, userID, id uuid.UUID, f Fields) (Evidence, error) {
	if err := invalid(f.validate()); err != nil {
		return Evidence{}, err
	}
	return r.transition(ctx, userID, id, ActionEdit, &f, nil)
}

// Reject declines a suggested fact. reason is optional.
func (r *Repository) Reject(ctx context.Context, userID, id uuid.UUID, reason string) (Evidence, error) {
	return r.transition(ctx, userID, id, ActionReject, nil, optional(reason))
}

// Withdraw takes back an accepted or edited fact. reason is optional.
func (r *Repository) Withdraw(ctx context.Context, userID, id uuid.UUID, reason string) (Evidence, error) {
	return r.transition(ctx, userID, id, ActionWithdraw, nil, optional(reason))
}

// AddLinks links a fact to more skills or requirements. A rejected fact is final
// and takes no new links. An existing link is kept as is.
func (r *Repository) AddLinks(ctx context.Context, userID, id uuid.UUID, links []LinkInput) (Evidence, error) {
	var problems []string
	if len(links) == 0 {
		problems = append(problems, "at least one link is required")
	}
	for i, l := range links {
		for _, p := range l.validateManual() {
			problems = append(problems, fmt.Sprintf("links[%d]: %s", i, p))
		}
	}
	if err := invalid(problems); err != nil {
		return Evidence{}, err
	}

	var ev Evidence
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		cur, err := load(ctx, tx, userID, id, true)
		if err != nil {
			return err
		}
		if cur.Status == StatusRejected {
			return fmt.Errorf("%w: a rejected fact takes no new links", ErrTransition)
		}
		if err := insertLinks(ctx, tx, userID, id, links); err != nil {
			return err
		}
		if err := writeAudit(ctx, tx, userID, "evidence.link", id, map[string]change{}, nil); err != nil {
			return err
		}
		ev, err = load(ctx, tx, userID, id, false)
		return err
	})
	return ev, err
}

// transition moves a fact to the next status, optionally with new fields, and
// writes the audit record in the same transaction. The row lock keeps two
// concurrent actions from both passing the status check (lifecycle, § 10 style).
func (r *Repository) transition(ctx context.Context, userID, id uuid.UUID, action Action, f *Fields, reason *string) (Evidence, error) {
	var ev Evidence
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		cur, err := load(ctx, tx, userID, id, true)
		if err != nil {
			return err
		}
		next, err := Next(cur.Status, action)
		if err != nil {
			return err
		}

		changes := map[string]change{"status": {From: cur.Status, To: next}}
		fields := cur.Fields
		if f != nil {
			diff := diffFields(cur.Fields, *f)
			if len(diff) == 0 {
				return fmt.Errorf("%w: nothing to change", ErrInvalid)
			}
			for k, v := range diff {
				changes[k] = v
			}
			fields = *f
		}

		_, err = tx.Exec(ctx, `
			UPDATE evidence
			SET status = $3, title = $4, description = $5, fact_type_id = $6,
			    period_from = $7, period_to = $8, source_url = $9, updated_at = CURRENT_TIMESTAMP
			WHERE id = $1 AND user_id = $2`,
			id, userID, next, fields.Title, fields.Description, fields.FactTypeID,
			fields.PeriodFrom, fields.PeriodTo, fields.SourceURL)
		if err != nil {
			return mapError(err)
		}
		if err := writeAudit(ctx, tx, userID, "evidence."+string(action), id, changes, reason); err != nil {
			return err
		}
		ev, err = load(ctx, tx, userID, id, false)
		return err
	})
	return ev, err
}

// insertLinks stores links of a fact of ownerID. A requirement must belong to one
// of the owner's tracks; with both targets set, the skill must be the
// requirement's skill (lifecycle, § 2).
func insertLinks(ctx context.Context, tx pgx.Tx, ownerID, evidenceID uuid.UUID, links []LinkInput) error {
	for i, l := range links {
		if l.RequirementID != nil {
			var versionID, skillID uuid.UUID
			var criterion string
			err := tx.QueryRow(ctx, `
				SELECT um.matrix_version_id, ms.skill_id, r.description
				FROM user_matrices um
				JOIN level_requirements r ON r.matrix_version_id = um.matrix_version_id AND r.id = $3
				JOIN matrix_skills ms ON ms.matrix_version_id = r.matrix_version_id AND ms.id = r.matrix_skill_id
				WHERE um.id = $2 AND um.user_id = $1`,
				ownerID, *l.TrackID, *l.RequirementID).Scan(&versionID, &skillID, &criterion)
			if errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("%w: links[%d]: requirement is not in the user's track", ErrInvalid, i)
			}
			if err != nil {
				return err
			}
			if l.SkillID != nil && *l.SkillID != skillID {
				return fmt.Errorf("%w: links[%d]: skill does not match the requirement", ErrInvalid, i)
			}

			_, err = tx.Exec(ctx, `
				INSERT INTO evidence_requirement
					(evidence_id, requirement_id, matrix_version_id, user_matrix_id, skill_id,
					 criterion_text, reason, confidence, created_by)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
				ON CONFLICT (evidence_id, requirement_id) DO NOTHING`,
				evidenceID, *l.RequirementID, versionID, *l.TrackID, skillID, criterion, l.Reason, l.Confidence, ownerID)
			if err != nil {
				return mapError(err)
			}
		}

		if l.SkillID != nil {
			// System skills and the owner's personal skills are visible to the owner.
			var visible bool
			err := tx.QueryRow(ctx, `
				SELECT EXISTS (SELECT 1 FROM skills
				               WHERE id = $1 AND (scope = 'system' OR owner_user_id = $2))`,
				*l.SkillID, ownerID).Scan(&visible)
			if err != nil {
				return err
			}
			if !visible {
				return fmt.Errorf("%w: links[%d]: unknown skill", ErrInvalid, i)
			}

			_, err = tx.Exec(ctx, `
				INSERT INTO evidence_skill (evidence_id, skill_id, reason, confidence, created_by)
				VALUES ($1, $2, $3, $4, $5)
				ON CONFLICT (evidence_id, skill_id) DO NOTHING`,
				evidenceID, *l.SkillID, l.Reason, l.Confidence, ownerID)
			if err != nil {
				return mapError(err)
			}
		}
	}
	return nil
}

const columns = `e.id, e.user_id, e.created_by, e.title, e.description, e.fact_type_id,
	e.period_from, e.period_to, e.source_url, e.source, e.external_id, e.status, e.created_at, e.updated_at`

func scan(row pgx.Row) (Evidence, error) {
	var ev Evidence
	err := row.Scan(&ev.ID, &ev.UserID, &ev.CreatedBy, &ev.Title, &ev.Description, &ev.FactTypeID,
		&ev.PeriodFrom, &ev.PeriodTo, &ev.SourceURL, &ev.Source, &ev.ExternalID, &ev.Status,
		&ev.CreatedAt, &ev.UpdatedAt)
	return ev, err
}

// load reads one fact of the owner with its links; forUpdate locks its row.
func load(ctx context.Context, q querier, userID, id uuid.UUID, forUpdate bool) (Evidence, error) {
	sql := `SELECT ` + columns + ` FROM evidence e WHERE e.id = $1 AND e.user_id = $2`
	if forUpdate {
		sql += ` FOR UPDATE`
	}
	ev, err := scan(q.QueryRow(ctx, sql, id, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Evidence{}, ErrNotFound
	}
	if err != nil {
		return Evidence{}, err
	}
	items := []Evidence{ev}
	if err := attachLinks(ctx, q, items); err != nil {
		return Evidence{}, err
	}
	return items[0], nil
}

func loadByExternalID(ctx context.Context, q querier, userID uuid.UUID, externalID string) (Evidence, error) {
	var id uuid.UUID
	err := q.QueryRow(ctx, `SELECT id FROM evidence WHERE user_id = $1 AND external_id = $2`,
		userID, externalID).Scan(&id)
	if err != nil {
		return Evidence{}, err
	}
	return load(ctx, q, userID, id, false)
}

// attachLinks fills the links of items with two queries for the whole page.
func attachLinks(ctx context.Context, q querier, items []Evidence) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(items))
	byID := make(map[uuid.UUID]*Evidence, len(items))
	for i := range items {
		ids[i] = items[i].ID
		byID[items[i].ID] = &items[i]
	}

	rows, err := q.Query(ctx, `
		SELECT evidence_id, skill_id, reason, confidence, created_by
		FROM evidence_skill WHERE evidence_id = ANY($1) ORDER BY created_at, skill_id`, ids)
	if err != nil {
		return err
	}
	_, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (struct{}, error) {
		var evidenceID uuid.UUID
		var l SkillLink
		if err := row.Scan(&evidenceID, &l.SkillID, &l.Reason, &l.Confidence, &l.CreatedBy); err != nil {
			return struct{}{}, err
		}
		byID[evidenceID].Skills = append(byID[evidenceID].Skills, l)
		return struct{}{}, nil
	})
	if err != nil {
		return err
	}

	rows, err = q.Query(ctx, `
		SELECT evidence_id, requirement_id, user_matrix_id, matrix_version_id, skill_id,
		       criterion_text, reason, confidence, created_by
		FROM evidence_requirement WHERE evidence_id = ANY($1) ORDER BY created_at, requirement_id`, ids)
	if err != nil {
		return err
	}
	_, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (struct{}, error) {
		var evidenceID uuid.UUID
		var l RequirementLink
		if err := row.Scan(&evidenceID, &l.RequirementID, &l.TrackID, &l.VersionID, &l.SkillID,
			&l.Criterion, &l.Reason, &l.Confidence, &l.CreatedBy); err != nil {
			return struct{}{}, err
		}
		byID[evidenceID].Requirements = append(byID[evidenceID].Requirements, l)
		return struct{}{}, nil
	})
	return err
}

// change is one changed value in the audit record.
type change struct {
	From any `json:"from"`
	To   any `json:"to"`
}

func diffFields(old, new Fields) map[string]change {
	diff := map[string]change{}
	if old.Title != new.Title {
		diff["title"] = change{old.Title, new.Title}
	}
	if old.Description != new.Description {
		diff["description"] = change{old.Description, new.Description}
	}
	if old.FactTypeID != new.FactTypeID {
		diff["fact_type_id"] = change{old.FactTypeID, new.FactTypeID}
	}
	if !old.PeriodFrom.Equal(new.PeriodFrom) {
		diff["period_from"] = change{old.PeriodFrom.Format(time.DateOnly), new.PeriodFrom.Format(time.DateOnly)}
	}
	if !old.PeriodTo.Equal(new.PeriodTo) {
		diff["period_to"] = change{old.PeriodTo.Format(time.DateOnly), new.PeriodTo.Format(time.DateOnly)}
	}
	if deref(old.SourceURL) != deref(new.SourceURL) {
		diff["source_url"] = change{old.SourceURL, new.SourceURL}
	}
	return diff
}

// writeAudit records who changed what and when (ER-модель, AuditLog).
func writeAudit(ctx context.Context, tx pgx.Tx, actorID uuid.UUID, action string, id uuid.UUID, changes map[string]change, reason *string) error {
	data, err := json.Marshal(changes)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO audit_logs (actor_user_id, action, entity_type, entity_id, changes, reason)
		VALUES ($1, $2, $3, $4, $5, $6)`, actorID, action, entityType, id, data, reason)
	if err != nil {
		return fmt.Errorf("write audit: %w", err)
	}
	return nil
}

// mapError turns broken references and checks into ErrInvalid.
func mapError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23503": // foreign_key_violation
			return fmt.Errorf("%w: unknown reference (%s)", ErrInvalid, pgErr.ConstraintName)
		case "23514": // check_violation
			return fmt.Errorf("%w: %s", ErrInvalid, pgErr.ConstraintName)
		}
	}
	return err
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
