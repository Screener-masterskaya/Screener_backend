package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgresStore implements Store and IdempotencyStore using PostgreSQL.
type PostgresStore struct {
	pool *pgxpool.Pool
}

// NewPostgresStore creates a PostgreSQL-backed Agent API store.
func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore {
	return &PostgresStore{pool: pool}
}

func nullableString(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// ResolveOwner verifies that configuredID is a non-nil existing user in PostgreSQL.
// Never falls back to an arbitrary row in users, preventing cross-tenant or demo-user data leaks.
func (s *PostgresStore) ResolveOwner(ctx context.Context, configuredID uuid.UUID) (uuid.UUID, error) {
	if configuredID == uuid.Nil {
		return uuid.Nil, ErrAgentOwnerNotFound
	}
	var id uuid.UUID
	err := s.pool.QueryRow(ctx, `SELECT id FROM users WHERE id = $1`, configuredID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrAgentOwnerNotFound
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("resolve agent owner: %w", err)
	}
	return id, nil
}

// ListActiveTracks returns active tracks owned by userID whose pinned matrix version
// is currently published or was previously published before archiving.
func (s *PostgresStore) ListActiveTracks(ctx context.Context, userID uuid.UUID) ([]TrackChoice, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT um.id, m.name, cl.name, tl.name
		FROM user_matrices um
		JOIN matrix_versions mv ON mv.id = um.matrix_version_id
		JOIN matrices m ON m.id = mv.matrix_id
		JOIN levels cl ON cl.matrix_version_id = um.matrix_version_id AND cl.id = um.current_level_id
		JOIN levels tl ON tl.matrix_version_id = um.matrix_version_id AND tl.id = um.target_level_id
		WHERE um.user_id = $1
		  AND um.status = 'active'
		  AND m.archived_at IS NULL
		  AND (mv.status = 'published' OR (mv.status = 'archived' AND mv.published_at IS NOT NULL))
		  AND (m.scope <> 'personal' OR m.owner_user_id = $1)
		ORDER BY m.name ASC, um.id ASC
	`, userID)
	if err != nil {
		return nil, fmt.Errorf("query active tracks: %w", err)
	}
	defer rows.Close()

	var tracks []TrackChoice
	for rows.Next() {
		var t TrackChoice
		if err := rows.Scan(&t.ID, &t.MatrixName, &t.CurrentLevelName, &t.TargetLevelName); err != nil {
			return nil, fmt.Errorf("scan active track: %w", err)
		}
		tracks = append(tracks, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate active tracks: %w", err)
	}
	return tracks, nil
}

// LoadGrowthContext reads the full growth context of the selected active track and one page of user evidence.
func (s *PostgresStore) LoadGrowthContext(ctx context.Context, query GrowthContextQuery) (GrowthContext, error) {
	if query.UserMatrixID == nil {
		return GrowthContext{}, ErrTrackNotFound
	}

	var out GrowthContext
	var matrixDesc string
	var currentDesc, targetDesc string

	err := s.pool.QueryRow(ctx, `
		SELECT
			u.id, u.display_name,
			um.id,
			m.id, m.name, m.description,
			mv.id, mv.version_no, mv.status,
			cl.id, cl.key, cl.name, cl.description, cl.position,
			tl.id, tl.key, tl.name, tl.description, tl.position
		FROM user_matrices um
		JOIN users u ON u.id = um.user_id
		JOIN matrix_versions mv ON mv.id = um.matrix_version_id
		JOIN matrices m ON m.id = mv.matrix_id
		JOIN levels cl ON cl.matrix_version_id = um.matrix_version_id AND cl.id = um.current_level_id
		JOIN levels tl ON tl.matrix_version_id = um.matrix_version_id AND tl.id = um.target_level_id
		WHERE um.id = $1
		  AND um.user_id = $2
		  AND um.status = 'active'
		  AND m.archived_at IS NULL
		  AND (mv.status = 'published' OR (mv.status = 'archived' AND mv.published_at IS NOT NULL))
		  AND (m.scope <> 'personal' OR m.owner_user_id = $2)
	`, *query.UserMatrixID, query.OwnerUserID).Scan(
		&out.User.ID, &out.User.DisplayName,
		&out.UserMatrixID,
		&out.Matrix.ID, &out.Matrix.Name, &matrixDesc,
		&out.MatrixVersion.ID, &out.MatrixVersion.VersionNo, &out.MatrixVersion.Status,
		&out.CurrentLevel.ID, &out.CurrentLevel.Key, &out.CurrentLevel.Name, &currentDesc, &out.CurrentLevel.Order,
		&out.TargetLevel.ID, &out.TargetLevel.Key, &out.TargetLevel.Name, &targetDesc, &out.TargetLevel.Order,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return GrowthContext{}, ErrTrackNotFound
	}
	if err != nil {
		return GrowthContext{}, fmt.Errorf("load track context: %w", err)
	}
	out.Matrix.Description = nullableString(matrixDesc)
	out.CurrentLevel.Description = nullableString(currentDesc)
	out.TargetLevel.Description = nullableString(targetDesc)

	var errLoad error
	out.Competencies, errLoad = s.loadCompetencies(ctx, out.MatrixVersion.ID)
	if errLoad != nil {
		return GrowthContext{}, errLoad
	}

	out.Skills, errLoad = s.loadSkills(ctx, out.MatrixVersion.ID)
	if errLoad != nil {
		return GrowthContext{}, errLoad
	}

	out.Requirements, errLoad = s.loadRequirements(ctx, out.UserMatrixID, out.MatrixVersion.ID, out.CurrentLevel.ID, out.TargetLevel.ID)
	if errLoad != nil {
		return GrowthContext{}, errLoad
	}

	out.Signals, errLoad = s.loadSignals(ctx, out.Skills)
	if errLoad != nil {
		return GrowthContext{}, errLoad
	}

	out.FactTypes, errLoad = s.loadFactTypes(ctx)
	if errLoad != nil {
		return GrowthContext{}, errLoad
	}

	out.Evidence, errLoad = s.loadEvidence(ctx, query)
	if errLoad != nil {
		return GrowthContext{}, errLoad
	}

	return out, nil
}

func (s *PostgresStore) loadCompetencies(ctx context.Context, versionID uuid.UUID) ([]Competency, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, name, weight, position
		FROM competency_groups
		WHERE matrix_version_id = $1
		ORDER BY position ASC, id ASC
	`, versionID)
	if err != nil {
		return nil, fmt.Errorf("load competencies: %w", err)
	}
	defer rows.Close()

	res := []Competency{}
	for rows.Next() {
		var c Competency
		if err := rows.Scan(&c.ID, &c.Name, &c.Weight, &c.Order); err != nil {
			return nil, fmt.Errorf("scan competency: %w", err)
		}
		res = append(res, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate competencies: %w", err)
	}
	return res, nil
}

func (s *PostgresStore) loadSkills(ctx context.Context, versionID uuid.UUID) ([]Skill, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT s.id, s.key, s.name, s.description, s.scope, ms.group_id, ms.active
		FROM matrix_skills ms
		JOIN skills s ON s.id = ms.skill_id
		WHERE ms.matrix_version_id = $1
		ORDER BY ms.position ASC, s.id ASC
	`, versionID)
	if err != nil {
		return nil, fmt.Errorf("load matrix skills: %w", err)
	}
	defer rows.Close()

	res := []Skill{}
	for rows.Next() {
		var sk Skill
		var desc string
		if err := rows.Scan(&sk.ID, &sk.Key, &sk.Name, &desc, &sk.Scope, &sk.GroupID, &sk.Active); err != nil {
			return nil, fmt.Errorf("scan matrix skill: %w", err)
		}
		sk.Description = nullableString(desc)
		res = append(res, sk)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate matrix skills: %w", err)
	}
	return res, nil
}

// loadRequirements reads current and target level requirements and merges personal_overrides
// automatically once the personal_overrides table is migrated.
func (s *PostgresStore) loadRequirements(ctx context.Context, trackID, versionID, currentLevelID, targetLevelID uuid.UUID) ([]Requirement, error) {
	hasOverrides, err := s.hasTable(ctx, "public.personal_overrides")
	if err != nil {
		return nil, err
	}

	var rows pgx.Rows
	if hasOverrides {
		rows, err = s.pool.Query(ctx, `
			SELECT lr.id, ms.skill_id, lr.level_id, lr.description,
			       COALESCE(po.description, lr.description),
			       po.id, po.revision,
			       lr.required, lr.critical, lr.weight
			FROM level_requirements lr
			JOIN matrix_skills ms ON ms.matrix_version_id = lr.matrix_version_id AND ms.id = lr.matrix_skill_id
			LEFT JOIN personal_overrides po ON po.user_matrix_id = $4 AND po.requirement_id = lr.id
			WHERE lr.matrix_version_id = $1
			  AND lr.level_id IN ($2, $3)
			ORDER BY lr.level_id ASC, lr.id ASC
		`, versionID, currentLevelID, targetLevelID, trackID)
	} else {
		rows, err = s.pool.Query(ctx, `
			SELECT lr.id, ms.skill_id, lr.level_id, lr.description,
			       lr.description,
			       NULL::uuid, NULL::integer,
			       lr.required, lr.critical, lr.weight
			FROM level_requirements lr
			JOIN matrix_skills ms ON ms.matrix_version_id = lr.matrix_version_id AND ms.id = lr.matrix_skill_id
			WHERE lr.matrix_version_id = $1
			  AND lr.level_id IN ($2, $3)
			ORDER BY lr.level_id ASC, lr.id ASC
		`, versionID, currentLevelID, targetLevelID)
	}
	if err != nil {
		return nil, fmt.Errorf("load requirements: %w", err)
	}
	defer rows.Close()

	res := []Requirement{}
	for rows.Next() {
		var req Requirement
		if err := rows.Scan(
			&req.ID, &req.SkillID, &req.LevelID, &req.Description,
			&req.CriterionText, &req.OverrideID, &req.OverrideRevision,
			&req.Required, &req.Critical, &req.Weight,
		); err != nil {
			return nil, fmt.Errorf("scan requirement: %w", err)
		}
		res = append(res, req)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate requirements: %w", err)
	}
	return res, nil
}

func (s *PostgresStore) loadSignals(ctx context.Context, skills []Skill) ([]Signal, error) {
	if len(skills) == 0 {
		return []Signal{}, nil
	}
	skillIDs := make([]uuid.UUID, 0, len(skills))
	for _, sk := range skills {
		skillIDs = append(skillIDs, sk.ID)
	}

	rows, err := s.pool.Query(ctx, `
		SELECT id, skill_id, description
		FROM evidence_signals
		WHERE skill_id = ANY($1)
		ORDER BY id ASC
	`, skillIDs)
	if err != nil {
		return nil, fmt.Errorf("load signals: %w", err)
	}
	defer rows.Close()

	res := []Signal{}
	for rows.Next() {
		var sig Signal
		if err := rows.Scan(&sig.ID, &sig.SkillID, &sig.Description); err != nil {
			return nil, fmt.Errorf("scan signal: %w", err)
		}
		res = append(res, sig)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate signals: %w", err)
	}
	return res, nil
}

func (s *PostgresStore) loadFactTypes(ctx context.Context) ([]FactType, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT key, name
		FROM fact_types
		ORDER BY key ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("load fact types: %w", err)
	}
	defer rows.Close()

	res := []FactType{}
	for rows.Next() {
		var ft FactType
		if err := rows.Scan(&ft.Key, &ft.Name); err != nil {
			return nil, fmt.Errorf("scan fact type: %w", err)
		}
		res = append(res, ft)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate fact types: %w", err)
	}
	return res, nil
}

func (s *PostgresStore) hasTable(ctx context.Context, regName string) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, regName).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check table %s: %w", regName, err)
	}
	return exists, nil
}

func (s *PostgresStore) hasTableTx(ctx context.Context, tx pgx.Tx, regName string) (bool, error) {
	var exists bool
	err := tx.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, regName).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check table %s: %w", regName, err)
	}
	return exists, nil
}

func (s *PostgresStore) loadEvidence(ctx context.Context, query GrowthContextQuery) (EvidencePage, error) {
	exists, err := s.hasTable(ctx, "public.evidence")
	if err != nil {
		return EvidencePage{}, err
	}
	if !exists {
		return EvidencePage{Items: []Evidence{}}, nil
	}

	args := []any{query.OwnerUserID}
	where := "e.user_id = $1"
	argIdx := 2

	if query.Period != nil {
		where += fmt.Sprintf(" AND e.period_from <= $%d AND e.period_to >= $%d", argIdx, argIdx+1)
		args = append(args, query.Period.To, query.Period.From)
		argIdx += 2
	}
	if query.Cursor != nil {
		where += fmt.Sprintf(" AND (e.created_at, e.id) < ($%d, $%d)", argIdx, argIdx+1)
		args = append(args, query.Cursor.CreatedAt, query.Cursor.ID)
		argIdx += 2
	}

	limit := query.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}
	if limit > MaxLimit {
		limit = MaxLimit
	}
	args = append(args, limit+1)

	sql := fmt.Sprintf(`
		SELECT e.id, e.external_id, e.title, e.description, ft.key,
		       e.period_from, e.period_to, e.source, e.source_url, e.status, e.created_at
		FROM evidence e
		JOIN fact_types ft ON ft.id = e.fact_type_id
		WHERE %s
		ORDER BY e.created_at DESC, e.id DESC
		LIMIT $%d
	`, where, argIdx)

	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return EvidencePage{}, fmt.Errorf("load evidence: %w", err)
	}
	defer rows.Close()

	items := []Evidence{}
	for rows.Next() {
		var ev Evidence
		if err := rows.Scan(
			&ev.ID, &ev.ExternalID, &ev.Title, &ev.Description, &ev.FactType,
			&ev.PeriodFrom, &ev.PeriodTo, &ev.Source, &ev.SourceURL, &ev.Status, &ev.CreatedAt,
		); err != nil {
			return EvidencePage{}, fmt.Errorf("scan evidence: %w", err)
		}
		ev.Period = FormatQuarter(ev.PeriodFrom, ev.PeriodTo)
		items = append(items, ev)
	}
	if err := rows.Err(); err != nil {
		return EvidencePage{}, fmt.Errorf("iterate evidence: %w", err)
	}

	var nextCursor *EvidenceCursor
	if len(items) > limit {
		items = items[:limit]
		last := items[len(items)-1]
		nextCursor = &EvidenceCursor{
			CreatedAt: last.CreatedAt.UTC(),
			ID:        last.ID,
		}
	}

	return EvidencePage{Items: items, NextCursor: nextCursor}, nil
}

// LoadTrackValidationContext loads the pinned matrix version, skills, and effective requirements of trackID.
func (s *PostgresStore) LoadTrackValidationContext(ctx context.Context, userID, trackID uuid.UUID) (TrackValidationContext, error) {
	var versionID, currentLevelID, targetLevelID uuid.UUID
	err := s.pool.QueryRow(ctx, `
		SELECT um.matrix_version_id, um.current_level_id, um.target_level_id
		FROM user_matrices um
		JOIN matrix_versions mv ON mv.id = um.matrix_version_id
		JOIN matrices m ON m.id = mv.matrix_id
		WHERE um.id = $1
		  AND um.user_id = $2
		  AND um.status = 'active'
		  AND m.archived_at IS NULL
		  AND (mv.status = 'published' OR (mv.status = 'archived' AND mv.published_at IS NOT NULL))
		  AND (m.scope <> 'personal' OR m.owner_user_id = $2)
	`, trackID, userID).Scan(&versionID, &currentLevelID, &targetLevelID)
	if errors.Is(err, pgx.ErrNoRows) {
		return TrackValidationContext{}, ErrTrackNotFound
	}
	if err != nil {
		return TrackValidationContext{}, fmt.Errorf("load track validation context: %w", err)
	}

	skills, err := s.loadSkills(ctx, versionID)
	if err != nil {
		return TrackValidationContext{}, err
	}
	reqs, err := s.loadRequirements(ctx, trackID, versionID, currentLevelID, targetLevelID)
	if err != nil {
		return TrackValidationContext{}, err
	}

	out := TrackValidationContext{
		UserMatrixID:    trackID,
		MatrixVersionID: versionID,
		SkillsByID:      make(map[uuid.UUID]Skill, len(skills)),
		SkillsByKey:     make(map[string][]Skill, len(skills)),
		Requirements:    make(map[uuid.UUID]Requirement, len(reqs)),
	}
	for _, sk := range skills {
		out.SkillsByID[sk.ID] = sk
		out.SkillsByKey[sk.Key] = append(out.SkillsByKey[sk.Key], sk)
	}
	for _, r := range reqs {
		out.Requirements[r.ID] = r
	}
	return out, nil
}

// FactTypeExists reports whether key exists in the fact_types dictionary.
func (s *PostgresStore) FactTypeExists(ctx context.Context, key string) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM fact_types WHERE key = $1)`, key).Scan(&exists)
	if err != nil {
		return false, fmt.Errorf("check fact type: %w", err)
	}
	return exists, nil
}

// FindEvidenceByExternalID looks up an existing evidence item by (user_id, external_id).
func (s *PostgresStore) FindEvidenceByExternalID(ctx context.Context, userID uuid.UUID, externalID string) (uuid.UUID, bool, error) {
	exists, err := s.hasTable(ctx, "public.evidence")
	if err != nil {
		return uuid.Nil, false, err
	}
	if !exists {
		return uuid.Nil, false, ErrEvidenceStorageNotReady
	}

	var id uuid.UUID
	err = s.pool.QueryRow(ctx, `
		SELECT id FROM evidence WHERE user_id = $1 AND external_id = $2
	`, userID, externalID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, false, nil
	}
	if err != nil {
		return uuid.Nil, false, fmt.Errorf("find evidence by external_id: %w", err)
	}
	return id, true, nil
}

// CreateEvidence atomically inserts a suggested evidence record, its proposed matches,
// and an audit_logs entry (when audit_logs exists). On a concurrent (user_id, external_id)
// conflict, it returns (existingID, false, nil) without modifying the existing record.
func (s *PostgresStore) CreateEvidence(ctx context.Context, input CreateEvidenceInput) (uuid.UUID, bool, error) {
	exists, err := s.hasTable(ctx, "public.evidence")
	if err != nil {
		return uuid.Nil, false, err
	}
	if !exists {
		return uuid.Nil, false, ErrEvidenceStorageNotReady
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return uuid.Nil, false, fmt.Errorf("begin evidence tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var evidenceID uuid.UUID
	err = tx.QueryRow(ctx, `
		INSERT INTO evidence (
			user_id, title, description, fact_type_id, source, source_url,
			external_id, period_from, period_to, status, created_by
		)
		SELECT $1, $2, $3, ft.id, $5, $6, $7, $8, $9, 'suggested', $1
		FROM fact_types ft
		WHERE ft.key = $4
		ON CONFLICT (user_id, external_id) WHERE external_id IS NOT NULL DO NOTHING
		RETURNING id
	`, input.UserID, input.Title, input.Description, input.FactType,
		input.Source, input.SourceURL, input.ExternalID, input.PeriodFrom, input.PeriodTo,
	).Scan(&evidenceID)

	if errors.Is(err, pgx.ErrNoRows) {
		// Concurrent insert created the same (user_id, external_id); report duplicate.
		err = tx.QueryRow(ctx, `
			SELECT id FROM evidence WHERE user_id = $1 AND external_id = $2
		`, input.UserID, input.ExternalID).Scan(&evidenceID)
		if err != nil {
			return uuid.Nil, false, fmt.Errorf("select existing evidence after conflict: %w", err)
		}
		if err := tx.Commit(ctx); err != nil {
			return uuid.Nil, false, fmt.Errorf("commit duplicate lookup tx: %w", err)
		}
		return evidenceID, false, nil
	}
	if err != nil {
		return uuid.Nil, false, fmt.Errorf("insert evidence: %w", err)
	}

	for _, m := range input.Matches {
		_, err = tx.Exec(ctx, `
			INSERT INTO evidence_match (
				evidence_id, skill_id, requirement_id, matrix_version_id, user_matrix_id,
				criterion_text, override_id, override_revision,
				confidence, reason, proposed_by
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		`, evidenceID, m.SkillID, m.RequirementID, m.MatrixVersionID, m.UserMatrixID,
			m.CriterionText, m.OverrideID, m.OverrideRev, m.Confidence, m.Reason, input.UserID)
		if err != nil {
			return uuid.Nil, false, fmt.Errorf("insert evidence_match: %w", err)
		}
	}

	hasAudit, err := s.hasTableTx(ctx, tx, "public.audit_logs")
	if err != nil {
		return uuid.Nil, false, err
	}
	if hasAudit {
		auditChanges, err := json.Marshal(map[string]any{
			"status": map[string]any{"from": nil, "to": "suggested"},
			"source": map[string]any{"from": nil, "to": input.Source},
		})
		if err != nil {
			return uuid.Nil, false, fmt.Errorf("marshal audit changes: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO audit_logs (actor_user_id, action, entity_type, entity_id, changes)
			VALUES ($1, 'evidence.import', 'evidence', $2, $3)
		`, input.UserID, evidenceID, auditChanges); err != nil {
			return uuid.Nil, false, fmt.Errorf("insert audit_logs: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return uuid.Nil, false, fmt.Errorf("commit evidence tx: %w", err)
	}
	return evidenceID, true, nil
}

// Acquire claims or replays an idempotency key for 24h, opportunistically pruning expired keys.
func (s *PostgresStore) Acquire(ctx context.Context, ownerID uuid.UUID, key, fingerprint string, ttl time.Duration) (IdempotencyAcquireResult, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return IdempotencyAcquireResult{}, fmt.Errorf("begin idempotency tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Clean expired records and stale in_progress locks (older than 2 minutes, e.g. after a crash),
	// including this key if expired/stale, plus a bounded batch.
	if _, err := tx.Exec(ctx, `
		DELETE FROM agent_idempotency_keys
		WHERE (owner_user_id = $1 AND idempotency_key = $2 AND (
		           expires_at <= CURRENT_TIMESTAMP
		           OR (status = 'in_progress' AND created_at <= CURRENT_TIMESTAMP - interval '2 minutes')
		      ))
		   OR ctid IN (
		       SELECT ctid FROM agent_idempotency_keys
		       WHERE expires_at <= CURRENT_TIMESTAMP
		          OR (status = 'in_progress' AND created_at <= CURRENT_TIMESTAMP - interval '2 minutes')
		       LIMIT 64
		   )
	`, ownerID, key); err != nil {
		return IdempotencyAcquireResult{}, fmt.Errorf("purge expired idempotency keys: %w", err)
	}

	tag, err := tx.Exec(ctx, `
		INSERT INTO agent_idempotency_keys (
			owner_user_id, idempotency_key, request_fingerprint, status, expires_at
		) VALUES ($1, $2, $3, 'in_progress', CURRENT_TIMESTAMP + $4::interval)
		ON CONFLICT (owner_user_id, idempotency_key) DO NOTHING
	`, ownerID, key, fingerprint, fmt.Sprintf("%d seconds", int(ttl.Seconds())))
	if err != nil {
		return IdempotencyAcquireResult{}, fmt.Errorf("insert idempotency key: %w", err)
	}

	if tag.RowsAffected() == 1 {
		if err := tx.Commit(ctx); err != nil {
			return IdempotencyAcquireResult{}, fmt.Errorf("commit idempotency acquire: %w", err)
		}
		return IdempotencyAcquireResult{State: IdempotencyAcquired}, nil
	}

	var existingFP, status string
	var respStatus *int
	var respBody []byte
	err = tx.QueryRow(ctx, `
		SELECT request_fingerprint, status, response_status, response_body
		FROM agent_idempotency_keys
		WHERE owner_user_id = $1 AND idempotency_key = $2
	`, ownerID, key).Scan(&existingFP, &status, &respStatus, &respBody)
	if err != nil {
		return IdempotencyAcquireResult{}, fmt.Errorf("select existing idempotency key: %w", err)
	}

	if existingFP != fingerprint {
		return IdempotencyAcquireResult{}, ErrIdempotencyKeyReused
	}
	if status == "in_progress" || respStatus == nil {
		return IdempotencyAcquireResult{}, ErrIdempotencyInProgress
	}

	if err := tx.Commit(ctx); err != nil {
		return IdempotencyAcquireResult{}, fmt.Errorf("commit idempotency replay: %w", err)
	}

	return IdempotencyAcquireResult{
		State:          IdempotencyReplay,
		ResponseStatus: *respStatus,
		ResponseBody:   respBody,
	}, nil
}

// Complete stores the final HTTP status and JSON payload for a claimed idempotency key.
func (s *PostgresStore) Complete(ctx context.Context, ownerID uuid.UUID, key string, status int, body []byte) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE agent_idempotency_keys
		SET status = 'completed', response_status = $3, response_body = $4::jsonb
		WHERE owner_user_id = $1 AND idempotency_key = $2
	`, ownerID, key, status, string(body))
	if err != nil {
		return fmt.Errorf("complete idempotency key: %w", err)
	}
	return nil
}

// Release removes an in_progress idempotency key when a 5xx failure prevented completion,
// allowing the client to retry with the same key.
func (s *PostgresStore) Release(ctx context.Context, ownerID uuid.UUID, key string) error {
	_, err := s.pool.Exec(ctx, `
		DELETE FROM agent_idempotency_keys
		WHERE owner_user_id = $1 AND idempotency_key = $2 AND status = 'in_progress'
	`, ownerID, key)
	if err != nil {
		return fmt.Errorf("release idempotency key: %w", err)
	}
	return nil
}
