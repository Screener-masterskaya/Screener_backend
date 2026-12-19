package agent_test

import (
	"context"
	"database/sql"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/require"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/Screener-masterskaya/Screener_backend/internal/agent"
)

// evidenceSchema59DDL mirrors migrations/20261214120000_create_evidence.sql (#59)
// so that PostgresStore queries and constraints (including composite FKs and CHECKs)
// are verified end-to-end even before #59 merges into main.
const evidenceSchema59DDL = `
CREATE TABLE IF NOT EXISTS audit_logs (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    occurred_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    actor_user_id uuid,
    action text NOT NULL,
    entity_type text NOT NULL,
    entity_id uuid NOT NULL,
    changes jsonb NOT NULL DEFAULT '{}'::jsonb,
    reason text,
    CONSTRAINT audit_logs_action_not_empty CHECK (action <> ''),
    CONSTRAINT audit_logs_entity_type_not_empty CHECK (entity_type <> ''),
    CONSTRAINT audit_logs_actor_user_id_fkey FOREIGN KEY (actor_user_id) REFERENCES users (id) ON DELETE RESTRICT
);

CREATE TABLE IF NOT EXISTS evidence (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    user_id uuid NOT NULL,
    created_by uuid NOT NULL,
    title text NOT NULL,
    description text,
    fact_type_id uuid NOT NULL,
    period_from date NOT NULL,
    period_to date NOT NULL,
    source text NOT NULL,
    source_url text,
    external_id text,
    status text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    updated_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT evidence_title_not_empty CHECK (title <> ''),
    CONSTRAINT evidence_period_check CHECK (period_from <= period_to),
    CONSTRAINT evidence_source_check CHECK (
        source IN ('manual', 'github', 'gitlab', 'jira', 'confluence', 'linear', 'ai_import', 'api', 'other')
    ),
    CONSTRAINT evidence_external_id_not_empty CHECK (external_id IS NULL OR external_id <> ''),
    CONSTRAINT evidence_status_check CHECK (status IN ('suggested', 'accepted', 'edited', 'rejected')),
    CONSTRAINT evidence_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE RESTRICT,
    CONSTRAINT evidence_created_by_fkey FOREIGN KEY (created_by) REFERENCES users (id) ON DELETE RESTRICT,
    CONSTRAINT evidence_fact_type_id_fkey FOREIGN KEY (fact_type_id) REFERENCES fact_types (id) ON DELETE RESTRICT
);

CREATE UNIQUE INDEX IF NOT EXISTS evidence_user_external_id_unique ON evidence (user_id, external_id) WHERE external_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS evidence_user_created_idx ON evidence (user_id, created_at DESC, id DESC);

CREATE TABLE IF NOT EXISTS evidence_match (
    id uuid PRIMARY KEY DEFAULT uuidv7(),
    evidence_id uuid NOT NULL,
    skill_id uuid,
    requirement_id uuid,
    matrix_version_id uuid,
    user_matrix_id uuid,
    criterion_text text,
    override_id uuid,
    override_revision integer,
    confidence double precision,
    reason text NOT NULL,
    proposed_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
    CONSTRAINT evidence_match_has_target CHECK (skill_id IS NOT NULL OR requirement_id IS NOT NULL),
    CONSTRAINT evidence_match_requirement_context CHECK (
        (requirement_id IS NULL AND matrix_version_id IS NULL AND user_matrix_id IS NULL AND criterion_text IS NULL)
            OR (requirement_id IS NOT NULL AND matrix_version_id IS NOT NULL AND user_matrix_id IS NOT NULL
                AND criterion_text IS NOT NULL AND criterion_text <> '')
    ),
    CONSTRAINT evidence_match_override_pair CHECK (
        (override_id IS NULL AND override_revision IS NULL)
            OR (override_id IS NOT NULL AND override_revision IS NOT NULL AND requirement_id IS NOT NULL)
    ),
    CONSTRAINT evidence_match_confidence_range CHECK (confidence IS NULL OR (confidence >= 0 AND confidence <= 1)),
    CONSTRAINT evidence_match_reason_not_empty CHECK (reason <> ''),
    CONSTRAINT evidence_match_evidence_id_fkey FOREIGN KEY (evidence_id) REFERENCES evidence (id) ON DELETE CASCADE,
    CONSTRAINT evidence_match_skill_id_fkey FOREIGN KEY (skill_id) REFERENCES skills (id) ON DELETE RESTRICT,
    CONSTRAINT evidence_match_requirement_fkey FOREIGN KEY (matrix_version_id, requirement_id)
        REFERENCES level_requirements (matrix_version_id, id) ON DELETE RESTRICT,
    CONSTRAINT evidence_match_track_fkey FOREIGN KEY (matrix_version_id, user_matrix_id)
        REFERENCES user_matrices (matrix_version_id, id) ON DELETE RESTRICT,
    CONSTRAINT evidence_match_proposed_by_fkey FOREIGN KEY (proposed_by) REFERENCES users (id) ON DELETE RESTRICT
);
`

func startTestPostgres(t *testing.T) (context.Context, *pgxpool.Pool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	t.Cleanup(cancel)

	container, err := tcpostgres.Run(ctx, "postgres:18.7-alpine3.24",
		tcpostgres.WithPassword("test-password"), tcpostgres.BasicWaitStrategies())
	if container != nil {
		t.Cleanup(func() {
			termCtx, termCancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer termCancel()
			require.NoError(t, container.Terminate(termCtx))
		})
	}
	require.NoError(t, err)

	dsn, err := container.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)

	db, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	defer db.Close()

	provider, err := goose.NewProvider(goose.DialectPostgres, db, os.DirFS("../../migrations"))
	require.NoError(t, err)
	_, err = provider.Up(ctx)
	require.NoError(t, err)
	// Verify reversible Down -> Up cycle of the new idempotency migration.
	_, err = provider.Down(ctx)
	require.NoError(t, err)
	_, err = provider.Up(ctx)
	require.NoError(t, err)

	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return ctx, pool
}

func TestPostgresStore_EndToEndWithSchema59AndRaces(t *testing.T) {
	ctx, pool := startTestPostgres(t)
	store := agent.NewPostgresStore(pool)

	// 1. ResolveOwner rejects uuid.Nil (no fallback to first user).
	var demoUser, ownerA, ownerB uuid.UUID
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO users (display_name, is_demo) VALUES ('Demo', true) RETURNING id`).Scan(&demoUser))
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ('Alice') RETURNING id`).Scan(&ownerA))
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO users (display_name) VALUES ('Bob') RETURNING id`).Scan(&ownerB))

	_, err := store.ResolveOwner(ctx, uuid.Nil)
	require.ErrorIs(t, err, agent.ErrAgentOwnerNotFound)

	resolvedA, err := store.ResolveOwner(ctx, ownerA)
	require.NoError(t, err)
	require.Equal(t, ownerA, resolvedA)

	// Seed dictionary & matrix fixture.
	var catID, skillSysID, skillOrgID, orgID, factTypeID uuid.UUID
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO organizations (name) VALUES ('Acme') RETURNING id`).Scan(&orgID))
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO skill_categories (key, name) VALUES ('arch', 'Architecture') RETURNING id`).Scan(&catID))
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO skills (key, name, description, category_id, scope, active) VALUES ('system-design', 'System Design', '', $1, 'system', true) RETURNING id`, catID).Scan(&skillSysID))
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO skills (key, name, description, category_id, scope, owner_organization_id, active) VALUES ('system-design', 'System Design Org', 'Org desc', $1, 'organization', $2, true) RETURNING id`, catID, orgID).Scan(&skillOrgID))
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO evidence_signals (skill_id, description) VALUES ($1, 'Writes ADRs') RETURNING id`, skillSysID).Scan(new(uuid.UUID)))
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO fact_types (key, name) VALUES ('pull-request', 'Pull Request') RETURNING id`).Scan(&factTypeID))

	var matrixID, versionID, discardedDraftID, lvlE3, lvlE4, groupID, ms1ID, ms2ID, reqID uuid.UUID
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO matrices (name, scope, visibility) VALUES ('Backend', 'system', 'public') RETURNING id`).Scan(&matrixID))
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO matrix_versions (matrix_id, version_no, status, published_at) VALUES ($1, 1, 'published', now()) RETURNING id`, matrixID).Scan(&versionID))
	// Discarded draft (status='archived' with published_at IS NULL) must NOT be selectable as an active track.
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO matrix_versions (matrix_id, version_no, status, published_at) VALUES ($1, 2, 'archived', NULL) RETURNING id`, matrixID).Scan(&discardedDraftID))

	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO levels (matrix_version_id, key, name, position) VALUES ($1, 'e3', 'E3', 1) RETURNING id`, versionID).Scan(&lvlE3))
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO levels (matrix_version_id, key, name, position) VALUES ($1, 'e4', 'E4', 2) RETURNING id`, versionID).Scan(&lvlE4))
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO competency_groups (matrix_version_id, logical_id, name, weight, position) VALUES ($1, uuidv7(), 'Core', 1, 1) RETURNING id`, versionID).Scan(&groupID))
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO matrix_skills (matrix_version_id, skill_id, group_id, position) VALUES ($1, $2, $3, 1) RETURNING id`, versionID, skillSysID, groupID).Scan(&ms1ID))
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO matrix_skills (matrix_version_id, skill_id, group_id, position) VALUES ($1, $2, $3, 2) RETURNING id`, versionID, skillOrgID, groupID).Scan(&ms2ID))
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO level_requirements (matrix_version_id, logical_id, matrix_skill_id, level_id, description) VALUES ($1, uuidv7(), $2, $3, 'Designs fault-tolerant services') RETURNING id`, versionID, ms1ID, lvlE4).Scan(&reqID))

	var trackA, trackB, discardedTrackA uuid.UUID
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO user_matrices (user_id, matrix_version_id, current_level_id, target_level_id) VALUES ($1, $2, $3, $4) RETURNING id`, ownerA, versionID, lvlE3, lvlE4).Scan(&trackA))
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO user_matrices (user_id, matrix_version_id, current_level_id, target_level_id) VALUES ($1, $2, $3, $4) RETURNING id`, ownerB, versionID, lvlE3, lvlE4).Scan(&trackB))

	// Also seed a track pointing to the discarded draft version to verify it is filtered out.
	var draftLvl uuid.UUID
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO levels (matrix_version_id, key, name, position) VALUES ($1, 'd1', 'D1', 1) RETURNING id`, discardedDraftID).Scan(&draftLvl))
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO user_matrices (user_id, matrix_version_id, current_level_id, target_level_id) VALUES ($1, $2, $3, $3) RETURNING id`, ownerA, discardedDraftID, draftLvl).Scan(&discardedTrackA))

	// 2. Before #59 migration: growth-context returns empty evidence[], batch write returns ErrEvidenceStorageNotReady (503).
	svcA := agent.NewService(store, store, ownerA)
	gcBefore, err := svcA.GetGrowthContext(ctx, agent.GrowthContextQuery{})
	require.NoError(t, err)
	require.Equal(t, trackA, gcBefore.UserMatrixID)
	require.Empty(t, gcBefore.Evidence.Items)

	_, _, err = store.FindEvidenceByExternalID(ctx, ownerA, "github:org/repo:pr:1")
	require.ErrorIs(t, err, agent.ErrEvidenceStorageNotReady)

	// Cross-user isolation: ownerA cannot read ownerB's track or discarded draft track.
	_, err = svcA.GetGrowthContext(ctx, agent.GrowthContextQuery{UserMatrixID: &trackB})
	require.ErrorIs(t, err, agent.ErrTrackNotFound)
	_, err = svcA.GetGrowthContext(ctx, agent.GrowthContextQuery{UserMatrixID: &discardedTrackA})
	require.ErrorIs(t, err, agent.ErrTrackNotFound)

	// 3. Apply #59 evidence + evidence_match + audit_logs schema.
	_, err = pool.Exec(ctx, evidenceSchema59DDL)
	require.NoError(t, err)

	// 4. Import batch for ownerA covering both requirement match and skill-only match (verifies #59 CHECK constraints & FKs!).
	reason := "Implemented retries and circuit breaker"
	conf := 0.91
	reqIDCopy := reqID
	skillOrgCopy := skillOrgID
	skillKey := "system-design"

	results, err := svcA.ImportEvidenceBatch(ctx, agent.BatchInput{
		Period:       "2026-Q3",
		UserMatrixID: &trackA,
		Items: []agent.BatchItemInput{
			{
				ExternalID:    "github:acme/pay:pr:101",
				ExternalIDSet: true,
				Title:         "Payment circuit breaker",
				FactType:      "pull-request",
				Source:        "github",
				MatchesSet:    true,
				Matches: []agent.BatchMatchInput{
					{
						RequirementID:       &reqIDCopy,
						OverrideIDSet:       true,
						OverrideID:          nil,
						OverrideRevisionSet: true,
						OverrideRevision:    nil,
						Confidence:          &conf,
						Reason:              &reason,
					},
					{
						SkillKey:   &skillKey,
						SkillID:    &skillOrgCopy,
						Confidence: &conf,
						Reason:     &reason,
					},
				},
			},
		},
	})
	require.NoError(t, err)
	require.Len(t, results, 1)
	require.Equal(t, "created", results[0].Status)
	require.NotNil(t, results[0].EvidenceID)

	// Verify audit_logs and evidence_match rows were created cleanly.
	var matchCount, auditCount int
	require.NoError(t, pool.QueryRow(ctx, `SELECT COUNT(*) FROM evidence_match WHERE evidence_id = $1 AND proposed_by = $2`, *results[0].EvidenceID, ownerA).Scan(&matchCount))
	require.Equal(t, 2, matchCount)
	require.NoError(t, pool.QueryRow(ctx, `SELECT COUNT(*) FROM audit_logs WHERE entity_id = $1 AND actor_user_id = $2`, *results[0].EvidenceID, ownerA).Scan(&auditCount))
	require.Equal(t, 1, auditCount)

	// 5. Concurrent CreateEvidence race on the same (user_id, external_id): exactly 1 created, 1 duplicate with same ID.
	const racers = 6
	var wg sync.WaitGroup
	wg.Add(racers)
	createdFlags := make([]bool, racers)
	returnedIDs := make([]uuid.UUID, racers)
	raceErrs := make([]error, racers)

	for i := 0; i < racers; i++ {
		go func(idx int) {
			defer wg.Done()
			id, created, cErr := store.CreateEvidence(ctx, agent.CreateEvidenceInput{
				UserID:     ownerA,
				ExternalID: "github:acme/pay:pr:race-1",
				Title:      "Concurrent fact",
				FactType:   "pull-request",
				PeriodFrom: time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC),
				PeriodTo:   time.Date(2026, 9, 30, 0, 0, 0, 0, time.UTC),
				Source:     "github",
			})
			returnedIDs[idx] = id
			createdFlags[idx] = created
			raceErrs[idx] = cErr
		}(i)
	}
	wg.Wait()

	createdTotal := 0
	for i := 0; i < racers; i++ {
		require.NoError(t, raceErrs[i])
		require.Equal(t, returnedIDs[0], returnedIDs[i])
		if createdFlags[i] {
			createdTotal++
		}
	}
	require.Equal(t, 1, createdTotal, "exactly one concurrent writer must report created=true")

	// Owner B can still import the exact same external_id independently (owner_user_id isolation).
	idB, createdB, err := store.CreateEvidence(ctx, agent.CreateEvidenceInput{
		UserID:     ownerB,
		ExternalID: "github:acme/pay:pr:race-1",
		Title:      "Bob's PR",
		FactType:   "pull-request",
		PeriodFrom: time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC),
		PeriodTo:   time.Date(2026, 9, 30, 0, 0, 0, 0, time.UTC),
		Source:     "github",
	})
	require.NoError(t, err)
	require.True(t, createdB)
	require.NotEqual(t, returnedIDs[0], idB)

	// Owner A's growth-context must only list Owner A's 2 facts (never Owner B's) and respect period overlap & cursor.
	// Insert a non-quarter arbitrary date fact for Owner A in Q2 to test period filtering & period=nil formatting.
	_, _, err = store.CreateEvidence(ctx, agent.CreateEvidenceInput{
		UserID:     ownerA,
		ExternalID: "github:acme/pay:pr:q2-custom",
		Title:      "Custom Q2 range",
		FactType:   "pull-request",
		PeriodFrom: time.Date(2026, 4, 10, 0, 0, 0, 0, time.UTC),
		PeriodTo:   time.Date(2026, 5, 20, 0, 0, 0, 0, time.UTC),
		Source:     "github",
	})
	require.NoError(t, err)

	gcQ3, err := svcA.GetGrowthContext(ctx, agent.GrowthContextQuery{
		Period: &agent.Period{
			Quarter: "2026-Q3",
			From:    time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC),
			To:      time.Date(2026, 9, 30, 0, 0, 0, 0, time.UTC),
		},
	})
	require.NoError(t, err)
	require.Len(t, gcQ3.Evidence.Items, 2)

	gcAllPage1, err := svcA.GetGrowthContext(ctx, agent.GrowthContextQuery{Limit: 2})
	require.NoError(t, err)
	require.Len(t, gcAllPage1.Evidence.Items, 2)
	require.NotNil(t, gcAllPage1.Evidence.NextCursor)
	// First item is newest ("Custom Q2 range"), whose period is not an exact quarter -> Period == nil.
	require.Nil(t, gcAllPage1.Evidence.Items[0].Period)

	gcAllPage2, err := svcA.GetGrowthContext(ctx, agent.GrowthContextQuery{
		Limit:  2,
		Cursor: gcAllPage1.Evidence.NextCursor,
	})
	require.NoError(t, err)
	require.Len(t, gcAllPage2.Evidence.Items, 1)
	require.Nil(t, gcAllPage2.Evidence.NextCursor)

	// 6. Idempotency: parallel Acquire race, Complete -> Replay, different fingerprint -> 422, TTL expiration.
	var idemWG sync.WaitGroup
	idemWG.Add(2)
	acqRes := make([]agent.IdempotencyAcquireResult, 2)
	acqErr := make([]error, 2)
	for i := 0; i < 2; i++ {
		go func(idx int) {
			defer idemWG.Done()
			acqRes[idx], acqErr[idx] = store.Acquire(ctx, ownerA, "idem-race", "fp-1", 24*time.Hour)
		}(i)
	}
	idemWG.Wait()

	acquiredCount, inProgressCount := 0, 0
	for i := 0; i < 2; i++ {
		if acqErr[i] == nil && acqRes[i].State == agent.IdempotencyAcquired {
			acquiredCount++
		} else if acqErr[i] == agent.ErrIdempotencyInProgress {
			inProgressCount++
		}
	}
	require.Equal(t, 1, acquiredCount)
	require.Equal(t, 1, inProgressCount)

	// Complete and replay.
	require.NoError(t, store.Complete(ctx, ownerA, "idem-race", 200, []byte(`{"items":[]}`)))
	replay, err := store.Acquire(ctx, ownerA, "idem-race", "fp-1", 24*time.Hour)
	require.NoError(t, err)
	require.Equal(t, agent.IdempotencyReplay, replay.State)
	require.Equal(t, 200, replay.ResponseStatus)

	// Reused key with different fingerprint -> ErrIdempotencyKeyReused.
	_, err = store.Acquire(ctx, ownerA, "idem-race", "fp-different", 24*time.Hour)
	require.ErrorIs(t, err, agent.ErrIdempotencyKeyReused)

	// Different owner can use the same Idempotency-Key independently.
	otherOwnerAcq, err := store.Acquire(ctx, ownerB, "idem-race", "fp-bob", 24*time.Hour)
	require.NoError(t, err)
	require.Equal(t, agent.IdempotencyAcquired, otherOwnerAcq.State)
	require.NoError(t, store.Release(ctx, ownerB, "idem-race"))

	// Force-expire key in Postgres and verify Acquire purges and re-acquires cleanly.
	_, err = pool.Exec(ctx, `UPDATE agent_idempotency_keys SET expires_at = CURRENT_TIMESTAMP - interval '1 second' WHERE owner_user_id = $1 AND idempotency_key = 'idem-race'`, ownerA)
	require.NoError(t, err)
	reacquired, err := store.Acquire(ctx, ownerA, "idem-race", "fp-new-after-24h", 24*time.Hour)
	require.NoError(t, err)
	require.Equal(t, agent.IdempotencyAcquired, reacquired.State)
}
