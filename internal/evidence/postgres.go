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
// another user behaves as missing (404 at the HTTP level). The owner is also the
// actor in the audit log.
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
// (lifecycle, § 1): each link is stored as the owner's match and confirmed in the
// same transaction. If a fact with the same external_id already exists, it is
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
		matchIDs, err := insertMatches(ctx, tx, userID, id, in.Links)
		if err != nil {
			return err
		}
		if err := confirmMatches(ctx, tx, id, userID, matchIDs); err != nil {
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

// Get returns one fact of the owner with its matches and links.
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
	// SkillID keeps facts with a confirmed link to the skill, directly or through
	// a requirement of it.
	SkillID *uuid.UUID
	// Statuses keeps facts in any of these statuses; empty means all.
	Statuses []Status
	Limit    int // default 50, capped at 200
	After    *Cursor
}

// Page is one page of facts. Next is nil on the last page.
type Page struct {
	Items []Evidence
	Next  *Cursor
}

// List returns the owner's facts, newest first (created_at DESC, id DESC, as
// EvidencePage in api/openapi.yaml), with keyset pagination.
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
	var statuses []string
	for _, s := range f.Statuses {
		statuses = append(statuses, string(s))
	}

	rows, err := r.pool.Query(ctx, `
		SELECT `+columns+`
		FROM evidence e
		WHERE e.user_id = $1
		  AND ($2::uuid IS NULL
		       OR EXISTS (SELECT 1 FROM evidence_skill es WHERE es.evidence_id = e.id AND es.skill_id = $2)
		       OR EXISTS (SELECT 1 FROM evidence_requirement er WHERE er.evidence_id = e.id AND er.skill_id = $2))
		  AND ($3::text[] IS NULL OR e.status = ANY($3))
		  AND ($4::timestamptz IS NULL OR (e.created_at, e.id) < ($4, $5::uuid))
		ORDER BY e.created_at DESC, e.id DESC
		LIMIT $6`, userID, f.SkillID, statuses, afterAt, afterID, limit+1)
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

// Accept accepts a suggested fact as is and confirms its matches.
func (r *Repository) Accept(ctx context.Context, userID, id uuid.UUID) (Evidence, error) {
	return r.transition(ctx, userID, id, ActionAccept, nil, nil)
}

// Edit changes a fact. On a suggested fact it means "accept with changes" and
// confirms its matches. Matches stay as proposed; user_id, source and external_id
// never change (lifecycle, § 2).
func (r *Repository) Edit(ctx context.Context, userID, id uuid.UUID, f Fields) (Evidence, error) {
	return r.EditFunc(ctx, userID, id, func(Fields) (Fields, error) { return f, nil })
}

// EditFunc is Edit where the new fields are computed from the current ones under
// the row lock, so a partial update (PATCH) never overwrites a concurrent change
// of fields it did not touch. An error from apply is returned as is.
func (r *Repository) EditFunc(ctx context.Context, userID, id uuid.UUID, apply func(Fields) (Fields, error)) (Evidence, error) {
	return r.transition(ctx, userID, id, ActionEdit, apply, nil)
}

// Reject declines a suggested fact. reason is optional.
func (r *Repository) Reject(ctx context.Context, userID, id uuid.UUID, reason string) (Evidence, error) {
	return r.transition(ctx, userID, id, ActionReject, nil, optional(reason))
}

// Withdraw takes back an accepted or edited fact. reason is optional.
func (r *Repository) Withdraw(ctx context.Context, userID, id uuid.UUID, reason string) (Evidence, error) {
	return r.transition(ctx, userID, id, ActionWithdraw, nil, optional(reason))
}

// AddLinks adds the owner's links to an accepted or edited fact: each becomes a
// match confirmed at once. A confirmed link is reused, not duplicated. A suggested
// fact is decided first, and a rejected one takes no new links.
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
		if !cur.Status.UsableForAssessment() {
			return fmt.Errorf("%w: links are added to an accepted or edited fact, not %s", ErrTransition, cur.Status)
		}
		matchIDs, err := insertMatches(ctx, tx, userID, id, links)
		if err != nil {
			return err
		}
		if err := confirmMatches(ctx, tx, id, userID, matchIDs); err != nil {
			return err
		}
		if err := writeAudit(ctx, tx, userID, "evidence.link", id,
			map[string]change{"matches": {From: nil, To: matchIDs}}, nil); err != nil {
			return err
		}
		ev, err = load(ctx, tx, userID, id, false)
		return err
	})
	return ev, err
}

// Delete removes a suggested fact with its matches. Other statuses are never
// deleted, only withdrawn: history and audit stay. The audit record survives the fact.
//
// Deleting frees the fact's external_id, so the agent's next import brings the same
// fact back. To get rid of an agent's junk for good, reject it instead: a rejected
// fact keeps its external_id and a repeated import returns it as a duplicate.
func (r *Repository) Delete(ctx context.Context, userID, id uuid.UUID) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		cur, err := load(ctx, tx, userID, id, true)
		if err != nil {
			return err
		}
		var used bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM assessment_item_evidence aie
				JOIN assessments a ON a.id = aie.assessment_id
				WHERE aie.evidence_id = $1 AND a.status = 'submitted'
			)`, id).Scan(&used); err != nil {
			return err
		}
		if used {
			return fmt.Errorf("%w: cannot delete a fact referenced by a submitted assessment", ErrInUse)
		}
		if !cur.Status.Deletable() {
			return fmt.Errorf("%w: only a suggested fact can be deleted, withdraw a %s one instead", ErrTransition, cur.Status)
		}

		if _, err := tx.Exec(ctx, `DELETE FROM evidence WHERE id = $1 AND user_id = $2`, id, userID); err != nil {
			return err
		}
		return writeAudit(ctx, tx, userID, "evidence.delete", id,
			map[string]change{"status": {From: cur.Status, To: nil}}, nil)
	})
}

// transition moves a fact to the next status, optionally with new fields, and
// writes the audit record in the same transaction. The row lock keeps two
// concurrent actions from both passing the status check.
func (r *Repository) transition(ctx context.Context, userID, id uuid.UUID, action Action, apply func(Fields) (Fields, error), reason *string) (Evidence, error) {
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
		if apply != nil {
			fields, err = apply(cur.Fields)
			if err != nil {
				return err
			}
			if err := invalid(fields.validate()); err != nil {
				return err
			}
			diff := diffFields(cur.Fields, fields)
			if len(diff) == 0 {
				return fmt.Errorf("%w: nothing to change", ErrInvalid)
			}
			for k, v := range diff {
				changes[k] = v
			}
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

		// Leaving suggested for accepted or edited confirms the proposed matches.
		if cur.Status == StatusSuggested && next.UsableForAssessment() {
			if err := confirmMatches(ctx, tx, id, userID, nil); err != nil {
				return err
			}
		}

		if err := writeAudit(ctx, tx, userID, "evidence."+string(action), id, changes, reason); err != nil {
			return err
		}
		ev, err = load(ctx, tx, userID, id, false)
		return err
	})
	return ev, err
}

// insertMatches stores the owner's links as matches without confidence. A
// requirement must belong to one of the owner's tracks; with both targets set,
// the skill must be the requirement's skill (lifecycle, § 2).
func insertMatches(ctx context.Context, tx pgx.Tx, ownerID, evidenceID uuid.UUID, links []LinkInput) ([]uuid.UUID, error) {
	ids := make([]uuid.UUID, 0, len(links))
	for i, l := range links {
		var versionID *uuid.UUID
		var criterion *string
		if l.RequirementID != nil {
			var version, skillID uuid.UUID
			var text string
			err := tx.QueryRow(ctx, `
				SELECT um.matrix_version_id, ms.skill_id, r.description
				FROM user_matrices um
				JOIN level_requirements r ON r.matrix_version_id = um.matrix_version_id AND r.id = $3
				JOIN matrix_skills ms ON ms.matrix_version_id = r.matrix_version_id AND ms.id = r.matrix_skill_id
				WHERE um.id = $2 AND um.user_id = $1`,
				ownerID, *l.TrackID, *l.RequirementID).Scan(&version, &skillID, &text)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, fmt.Errorf("%w: links[%d]: requirement is not in the user's track", ErrInvalid, i)
			}
			if err != nil {
				return nil, err
			}
			if l.SkillID != nil && *l.SkillID != skillID {
				return nil, fmt.Errorf("%w: links[%d]: skill does not match the requirement", ErrInvalid, i)
			}
			versionID, criterion = &version, &text
		}

		if l.SkillID != nil {
			// System skills and the owner's personal skills are visible to the owner.
			var visible bool
			err := tx.QueryRow(ctx, `
				SELECT EXISTS (SELECT 1 FROM skills
				               WHERE id = $1 AND (scope = 'system' OR owner_user_id = $2))`,
				*l.SkillID, ownerID).Scan(&visible)
			if err != nil {
				return nil, err
			}
			if !visible {
				return nil, fmt.Errorf("%w: links[%d]: unknown skill", ErrInvalid, i)
			}
		}

		var id uuid.UUID
		err := tx.QueryRow(ctx, `
			INSERT INTO evidence_match
				(evidence_id, skill_id, requirement_id, matrix_version_id, user_matrix_id, criterion_text,
				 override_id, override_revision, confidence, reason, proposed_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
			RETURNING id`,
			evidenceID, l.SkillID, l.RequirementID, versionID, l.TrackID, criterion,
			l.OverrideID, l.OverrideRevision, l.Confidence, l.Reason, ownerID).Scan(&id)
		if err != nil {
			return nil, mapError(err)
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// confirmMatches turns matches of a fact into confirmed links; matchIDs nil means
// all matches of the fact. A link that already exists is reused (ON CONFLICT DO
// NOTHING), so a repeated confirmation never duplicates it. The first match of a
// target, by time, becomes the link's origin.
func confirmMatches(ctx context.Context, tx pgx.Tx, evidenceID, actorID uuid.UUID, matchIDs []uuid.UUID) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO evidence_skill (evidence_id, skill_id, match_id, created_by)
		SELECT m.evidence_id, m.skill_id, m.id, $3
		FROM evidence_match m
		WHERE m.evidence_id = $1 AND m.skill_id IS NOT NULL AND ($2::uuid[] IS NULL OR m.id = ANY($2))
		ORDER BY m.created_at, m.id
		ON CONFLICT (evidence_id, skill_id) DO NOTHING`, evidenceID, matchIDs, actorID)
	if err != nil {
		return mapError(err)
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO evidence_requirement
			(evidence_id, requirement_id, matrix_version_id, user_matrix_id, skill_id, criterion_text,
			 override_id, override_revision, match_id, created_by)
		SELECT m.evidence_id, m.requirement_id, m.matrix_version_id, m.user_matrix_id, ms.skill_id,
		       m.criterion_text, m.override_id, m.override_revision, m.id, $3
		FROM evidence_match m
		JOIN level_requirements r ON r.matrix_version_id = m.matrix_version_id AND r.id = m.requirement_id
		JOIN matrix_skills ms ON ms.matrix_version_id = r.matrix_version_id AND ms.id = r.matrix_skill_id
		WHERE m.evidence_id = $1 AND m.requirement_id IS NOT NULL AND ($2::uuid[] IS NULL OR m.id = ANY($2))
		ORDER BY m.created_at, m.id
		ON CONFLICT ON CONSTRAINT evidence_requirement_link_unique DO NOTHING`, evidenceID, matchIDs, actorID)
	return mapError(err)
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

// load reads one fact of the owner with its matches and links; forUpdate locks its row.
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

// attachLinks fills matches, links and dictionary names of items. Names are joined
// here beside the ids so the API can show them without a second round trip.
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

	collect := func(sql string, each func(pgx.CollectableRow) error) error {
		rows, err := q.Query(ctx, sql, ids)
		if err != nil {
			return err
		}
		_, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (struct{}, error) {
			return struct{}{}, each(row)
		})
		return err
	}

	err := collect(`
		SELECT e.id, ft.name
		FROM evidence e
		JOIN fact_types ft ON ft.id = e.fact_type_id
		WHERE e.id = ANY($1)`,
		func(row pgx.CollectableRow) error {
			var id uuid.UUID
			var name string
			if err := row.Scan(&id, &name); err != nil {
				return err
			}
			byID[id].FactTypeName = name
			return nil
		})
	if err != nil {
		return err
	}

	err = collect(`
		SELECT em.evidence_id, em.id, em.skill_id, em.requirement_id, em.user_matrix_id,
		       em.matrix_version_id, em.criterion_text, em.override_id, em.override_revision,
		       em.confidence, em.reason, em.proposed_by, em.created_at,
		       COALESCE(direct.name, via_requirement.name)
		FROM evidence_match em
		LEFT JOIN skills direct ON direct.id = em.skill_id
		LEFT JOIN level_requirements lr
		       ON lr.matrix_version_id = em.matrix_version_id AND lr.id = em.requirement_id
		LEFT JOIN matrix_skills ms
		       ON ms.matrix_version_id = lr.matrix_version_id AND ms.id = lr.matrix_skill_id
		LEFT JOIN skills via_requirement ON via_requirement.id = ms.skill_id
		WHERE em.evidence_id = ANY($1)
		ORDER BY em.created_at, em.id`,
		func(row pgx.CollectableRow) error {
			var evidenceID uuid.UUID
			var m Match
			if err := row.Scan(&evidenceID, &m.ID, &m.SkillID, &m.RequirementID, &m.TrackID, &m.VersionID,
				&m.Criterion, &m.OverrideID, &m.OverrideRevision, &m.Confidence, &m.Reason, &m.ProposedBy,
				&m.CreatedAt, &m.SkillName); err != nil {
				return err
			}
			byID[evidenceID].Matches = append(byID[evidenceID].Matches, m)
			return nil
		})
	if err != nil {
		return err
	}

	err = collect(`
		SELECT es.evidence_id, es.skill_id, s.name, es.match_id, es.created_by
		FROM evidence_skill es
		JOIN skills s ON s.id = es.skill_id
		WHERE es.evidence_id = ANY($1)
		ORDER BY es.created_at, es.skill_id`,
		func(row pgx.CollectableRow) error {
			var evidenceID uuid.UUID
			var l SkillLink
			if err := row.Scan(&evidenceID, &l.SkillID, &l.SkillName, &l.MatchID, &l.CreatedBy); err != nil {
				return err
			}
			byID[evidenceID].Skills = append(byID[evidenceID].Skills, l)
			return nil
		})
	if err != nil {
		return err
	}

	return collect(`
		SELECT er.evidence_id, er.requirement_id, er.user_matrix_id, er.matrix_version_id,
		       er.skill_id, s.name, er.criterion_text, er.override_id, er.override_revision,
		       er.match_id, er.created_by
		FROM evidence_requirement er
		JOIN skills s ON s.id = er.skill_id
		WHERE er.evidence_id = ANY($1)
		ORDER BY er.created_at, er.id`,
		func(row pgx.CollectableRow) error {
			var evidenceID uuid.UUID
			var l RequirementLink
			if err := row.Scan(&evidenceID, &l.RequirementID, &l.TrackID, &l.VersionID, &l.SkillID,
				&l.SkillName, &l.Criterion, &l.OverrideID, &l.OverrideRevision, &l.MatchID, &l.CreatedBy); err != nil {
				return err
			}
			byID[evidenceID].Requirements = append(byID[evidenceID].Requirements, l)
			return nil
		})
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
	if deref(old.Description) != deref(new.Description) || (old.Description == nil) != (new.Description == nil) {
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
	if deref(old.SourceURL) != deref(new.SourceURL) || (old.SourceURL == nil) != (new.SourceURL == nil) {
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
