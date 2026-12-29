package evidence

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
)

func startDatabase(t *testing.T) *pgxpool.Pool {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	container, err := tcpostgres.Run(ctx, "postgres:18.7-alpine3.24",
		tcpostgres.WithDatabase("evidence"),
		tcpostgres.WithUsername("evidence"),
		tcpostgres.WithPassword("test-password"),
		tcpostgres.BasicWaitStrategies(),
	)
	if container != nil {
		t.Cleanup(func() {
			cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cleanupCancel()
			assert.NoError(t, container.Terminate(cleanupCtx))
		})
	}
	require.NoError(t, err, "start test postgres")

	databaseURL, err := container.ConnectionString(ctx, "sslmode=disable")
	require.NoError(t, err)

	db, err := sql.Open("pgx", databaseURL)
	require.NoError(t, err)
	defer func() { assert.NoError(t, db.Close()) }()

	provider, err := goose.NewProvider(goose.DialectPostgres, db, os.DirFS("../../migrations"))
	require.NoError(t, err)
	_, err = provider.Up(ctx)
	require.NoError(t, err, "apply migrations")

	pool, err := pgxpool.New(ctx, databaseURL)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return pool
}

// fixture is a small world: two users, a fact type, skills, a published matrix
// version with one requirement per skill and a track of each user.
type fixture struct {
	owner, other         uuid.UUID
	factType             uuid.UUID
	sqlSkill, cacheSkill uuid.UUID
	otherPersonalSkill   uuid.UUID
	sqlReq, cacheReq     uuid.UUID
	ownerTrack           uuid.UUID
	otherTrack           uuid.UUID
}

func seedFixture(t *testing.T, pool *pgxpool.Pool) fixture {
	t.Helper()
	ctx := context.Background()
	f := fixture{owner: uuid.New(), other: uuid.New(), factType: uuid.New(),
		sqlSkill: uuid.New(), cacheSkill: uuid.New(), otherPersonalSkill: uuid.New(),
		sqlReq: uuid.New(), cacheReq: uuid.New(), ownerTrack: uuid.New(), otherTrack: uuid.New()}

	matrix, version, level, group := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	msSQL, msCache, category := uuid.New(), uuid.New(), uuid.New()

	exec := func(query string, args ...any) {
		t.Helper()
		_, err := pool.Exec(ctx, query, args...)
		require.NoError(t, err, query)
	}
	exec(`INSERT INTO users (id, display_name) VALUES ($1, 'Owner'), ($2, 'Other')`, f.owner, f.other)
	exec(`INSERT INTO fact_types (id, key, name) VALUES ($1, 'code-review', 'Code Review')`, f.factType)
	exec(`INSERT INTO skill_categories (id, key, name) VALUES ($1, 'databases', 'Databases')`, category)
	exec(`INSERT INTO skills (id, key, name, category_id, scope, active) VALUES
		($1, 'sql', 'SQL', $3, 'system', true), ($2, 'caching', 'Caching', $3, 'system', true)`,
		f.sqlSkill, f.cacheSkill, category)
	exec(`INSERT INTO skills (id, key, name, category_id, scope, owner_user_id, active)
		VALUES ($1, 'secret', 'Secret', $2, 'personal', $3, true)`, f.otherPersonalSkill, category, f.other)
	exec(`INSERT INTO matrices (id, name, scope, visibility) VALUES ($1, 'Backend', 'system', 'public')`, matrix)
	exec(`INSERT INTO matrix_versions (id, matrix_id, version_no, status, published_at)
		VALUES ($1, $2, 1, 'published', now())`, version, matrix)
	exec(`INSERT INTO levels (id, matrix_version_id, key, name, position) VALUES ($1, $2, 'e1', 'E1', 1)`, level, version)
	exec(`INSERT INTO competency_groups (id, matrix_version_id, logical_id, name, position)
		VALUES ($1, $2, gen_random_uuid(), 'Data', 1)`, group, version)
	exec(`INSERT INTO matrix_skills (id, matrix_version_id, skill_id, group_id, position) VALUES
		($1, $3, $4, $5, 1), ($2, $3, $6, $5, 2)`, msSQL, msCache, version, f.sqlSkill, group, f.cacheSkill)
	exec(`INSERT INTO level_requirements (id, matrix_version_id, logical_id, matrix_skill_id, level_id, description) VALUES
		($1, $3, gen_random_uuid(), $4, $6, 'Пишет запрос с соединением таблиц'),
		($2, $3, gen_random_uuid(), $5, $6, 'Добавляет кэш с TTL')`,
		f.sqlReq, f.cacheReq, version, msSQL, msCache, level)
	exec(`INSERT INTO user_matrices (id, user_id, matrix_version_id, current_level_id, target_level_id) VALUES
		($1, $3, $5, $6, $6), ($2, $4, $5, $6, $6)`, f.ownerTrack, f.otherTrack, f.owner, f.other, version, level)
	return f
}

func (f fixture) manual(title string, links ...LinkInput) NewEvidence {
	if len(links) == 0 {
		links = []LinkInput{{SkillID: ptr(f.sqlSkill), Reason: "SQL в отчёте"}}
	}
	return NewEvidence{
		Fields: Fields{
			Title:       title,
			Description: ptr("Подробности"),
			FactTypeID:  f.factType,
			PeriodFrom:  time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC),
			PeriodTo:    time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC),
			SourceURL:   ptr("https://example.com/pr/1"),
		},
		Source:     "github",
		ExternalID: ptr("github:org/repo:pr:" + title),
		Links:      links,
	}
}

func (f fixture) manualWithExternalID(title, source, externalID string) NewEvidence {
	n := f.manual(title)
	n.Source, n.ExternalID = source, &externalID
	return n
}

func (f fixture) manualFor(title string, links ...LinkInput) NewEvidence {
	n := f.manual(title, links...)
	n.ExternalID = nil
	return n
}

type auditRow struct {
	Actor   *uuid.UUID
	Action  string
	Changes map[string]change
	Reason  *string
	At      time.Time
}

func audits(t *testing.T, pool *pgxpool.Pool, id uuid.UUID) []auditRow {
	t.Helper()

	rows, err := pool.Query(context.Background(), `
		SELECT actor_user_id, action, changes, reason, occurred_at
		FROM audit_logs WHERE entity_type = 'evidence' AND entity_id = $1 ORDER BY occurred_at, id`, id)
	require.NoError(t, err)
	defer rows.Close()

	var out []auditRow
	for rows.Next() {
		var r auditRow
		var raw []byte
		require.NoError(t, rows.Scan(&r.Actor, &r.Action, &raw, &r.Reason, &r.At))
		require.NoError(t, json.Unmarshal(raw, &r.Changes))
		out = append(out, r)
	}
	require.NoError(t, rows.Err())
	return out
}

// insertSuggested stands in for the batch import of #65: a suggested fact with
// an agent's match to sqlSkill (confidence 0.87).
func insertSuggested(t *testing.T, pool *pgxpool.Pool, f fixture, title string) uuid.UUID {
	t.Helper()
	ctx := context.Background()

	var id uuid.UUID
	err := pool.QueryRow(ctx, `
		INSERT INTO evidence (user_id, created_by, title, fact_type_id, period_from, period_to, source, external_id, status)
		VALUES ($1, $1, $2, $3, '2026-10-01', '2026-12-31', 'ai_import', $4, 'suggested') RETURNING id`,
		f.owner, title, f.factType, "ai_import:"+title).Scan(&id)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `
		INSERT INTO evidence_match (evidence_id, skill_id, confidence, reason, proposed_by)
		VALUES ($1, $2, 0.87, 'Агент нашёл SQL в PR', $3)`, id, f.sqlSkill, f.owner)
	require.NoError(t, err)
	return id
}

func countRows(t *testing.T, pool *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var n int
	require.NoError(t, pool.QueryRow(context.Background(), query, args...).Scan(&n))
	return n
}

func TestRepository(t *testing.T) {
	if testing.Short() {
		t.Skip("needs Docker")
	}

	pool := startDatabase(t)
	repo := NewRepository(pool)
	f := seedFixture(t, pool)
	ctx := context.Background()

	t.Run("manual fact is accepted at once and reads back without loss", func(t *testing.T) {
		in := f.manual("roundtrip", LinkInput{SkillID: ptr(f.sqlSkill), RequirementID: ptr(f.sqlReq), TrackID: ptr(f.ownerTrack), Reason: "Запросы в отчёте"})

		ev, created, err := repo.Create(ctx, f.owner, in)
		require.NoError(t, err)
		assert.True(t, created)
		assert.Equal(t, StatusAccepted, ev.Status)

		got, err := repo.Get(ctx, f.owner, ev.ID)
		require.NoError(t, err)
		assert.Equal(t, in.Title, got.Title)
		assert.Equal(t, in.Description, got.Description)
		assert.Equal(t, f.factType, got.FactTypeID)
		assert.Equal(t, "github", got.Source)
		assert.Equal(t, in.SourceURL, got.SourceURL)
		assert.Equal(t, in.ExternalID, got.ExternalID)
		assert.True(t, in.PeriodFrom.Equal(got.PeriodFrom))
		assert.True(t, in.PeriodTo.Equal(got.PeriodTo))
		assert.Equal(t, f.owner, got.CreatedBy)
		assert.Equal(t, "Code Review", got.FactTypeName)

		// The owner's link is a match without confidence, confirmed at once.
		require.Len(t, got.Matches, 1)
		m := got.Matches[0]
		assert.Nil(t, m.Confidence, "a manual match has no confidence")
		assert.Equal(t, "SQL", *m.SkillName)
		assert.Equal(t, "Запросы в отчёте", m.Reason)
		assert.Equal(t, f.owner, m.ProposedBy)
		require.Len(t, got.Skills, 1)
		assert.Equal(t, "SQL", got.Skills[0].SkillName)
		assert.Equal(t, m.ID, got.Skills[0].MatchID)
		require.Len(t, got.Requirements, 1)
		assert.Equal(t, "Пишет запрос с соединением таблиц", got.Requirements[0].Criterion)
		assert.Equal(t, f.sqlSkill, got.Requirements[0].SkillID)
		assert.Equal(t, "SQL", got.Requirements[0].SkillName)
		assert.Equal(t, f.ownerTrack, got.Requirements[0].TrackID)
		assert.Equal(t, m.ID, got.Requirements[0].MatchID)

		a := audits(t, pool, ev.ID)
		require.Len(t, a, 1)
		assert.Equal(t, "evidence.create", a[0].Action)
		assert.Equal(t, &f.owner, a[0].Actor)
		assert.Equal(t, "accepted", a[0].Changes["status"].To)
	})

	t.Run("description may be empty", func(t *testing.T) {
		in := f.manualFor("no-description")
		in.Description = nil
		ev, _, err := repo.Create(ctx, f.owner, in)
		require.NoError(t, err)
		assert.Nil(t, ev.Description)
	})

	t.Run("same external_id creates no second fact and keeps rejected", func(t *testing.T) {
		first, created, err := repo.Create(ctx, f.owner, f.manual("dup"))
		require.NoError(t, err)
		require.True(t, created)
		_, err = repo.Withdraw(ctx, f.owner, first.ID, "не моё")
		require.NoError(t, err)

		again, created, err := repo.Create(ctx, f.owner, f.manual("dup"))
		require.NoError(t, err)
		assert.False(t, created)
		assert.Equal(t, first.ID, again.ID)
		assert.Equal(t, StatusRejected, again.Status, "a repeat does not bring a rejected fact back")
		assert.Equal(t, 1, countRows(t, pool, `SELECT count(*) FROM evidence WHERE external_id = 'github:org/repo:pr:dup'`))
	})

	t.Run("links follow the rules", func(t *testing.T) {
		tests := []struct {
			name string
			link LinkInput
		}{
			{"skill does not match the requirement", LinkInput{SkillID: ptr(f.cacheSkill), RequirementID: ptr(f.sqlReq), TrackID: ptr(f.ownerTrack), Reason: "r"}},
			{"requirement of another user's track", LinkInput{RequirementID: ptr(f.sqlReq), TrackID: ptr(f.otherTrack), Reason: "r"}},
			{"another user's personal skill", LinkInput{SkillID: ptr(f.otherPersonalSkill), Reason: "r"}},
			{"unknown skill", LinkInput{SkillID: ptr(uuid.New()), Reason: "r"}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				_, _, err := repo.Create(ctx, f.owner, f.manual("bad-"+tt.name, tt.link))
				require.ErrorIs(t, err, ErrInvalid)
			})
		}
		assert.Zero(t, countRows(t, pool, `SELECT count(*) FROM evidence WHERE title LIKE 'bad-%'`), "a failed create leaves nothing behind")
	})

	t.Run("override pair is kept on the requirement link", func(t *testing.T) {
		override := uuid.New()
		ev, _, err := repo.Create(ctx, f.owner, f.manualFor("override", LinkInput{
			RequirementID: ptr(f.cacheReq), TrackID: ptr(f.ownerTrack), OverrideID: &override, OverrideRevision: ptr(3), Reason: "r",
		}))
		require.NoError(t, err)
		require.Len(t, ev.Requirements, 1)
		assert.Equal(t, &override, ev.Requirements[0].OverrideID)
		assert.Equal(t, ptr(3), ev.Requirements[0].OverrideRevision)
	})

	t.Run("a requirement link is unique per track and override revision", func(t *testing.T) {
		// ER model: UNIQUE NULLS NOT DISTINCT (evidence_id, user_matrix_id, requirement_id,
		// override_id, override_revision). Another track or a new revision is a separate link.
		secondTrack := uuid.New()
		_, err := pool.Exec(ctx, `
			INSERT INTO user_matrices (id, user_id, matrix_version_id, current_level_id, target_level_id)
			SELECT $1, user_id, matrix_version_id, current_level_id, target_level_id FROM user_matrices WHERE id = $2`,
			secondTrack, f.ownerTrack)
		require.NoError(t, err)

		viaTrack := func(track uuid.UUID) LinkInput {
			return LinkInput{RequirementID: ptr(f.sqlReq), TrackID: ptr(track), Reason: "r"}
		}
		withRevision := func(override uuid.UUID, rev int) LinkInput {
			l := viaTrack(f.ownerTrack)
			l.OverrideID, l.OverrideRevision = &override, &rev
			return l
		}

		ev, _, err := repo.Create(ctx, f.owner, f.manualFor("per-track", viaTrack(f.ownerTrack), viaTrack(secondTrack)))
		require.NoError(t, err)
		assert.Len(t, ev.Requirements, 2, "the same requirement in two tracks is two links")

		ev, err = repo.AddLinks(ctx, f.owner, ev.ID, []LinkInput{viaTrack(f.ownerTrack)})
		require.NoError(t, err)
		assert.Len(t, ev.Requirements, 2, "the original criterion is not duplicated (NULLS NOT DISTINCT)")

		override := uuid.New()
		ev, err = repo.AddLinks(ctx, f.owner, ev.ID, []LinkInput{withRevision(override, 1)})
		require.NoError(t, err)
		assert.Len(t, ev.Requirements, 3, "an edited criterion is a separate link")
		ev, err = repo.AddLinks(ctx, f.owner, ev.ID, []LinkInput{withRevision(override, 2)})
		require.NoError(t, err)
		assert.Len(t, ev.Requirements, 4, "a new revision is a separate link")
		ev, err = repo.AddLinks(ctx, f.owner, ev.ID, []LinkInput{withRevision(override, 2)})
		require.NoError(t, err)
		assert.Len(t, ev.Requirements, 4, "the same revision is reused")
	})

	t.Run("accepting a suggestion creates the link, a repeat reuses it", func(t *testing.T) {
		id := insertSuggested(t, pool, f, "suggest-accept")
		before, err := repo.Get(ctx, f.owner, id)
		require.NoError(t, err)
		assert.Empty(t, before.Skills, "a suggested fact has no confirmed links")

		ev, err := repo.Accept(ctx, f.owner, id)
		require.NoError(t, err)
		assert.Equal(t, StatusAccepted, ev.Status)
		require.Len(t, ev.Skills, 1)
		assert.Equal(t, ev.Matches[0].ID, ev.Skills[0].MatchID)

		again, err := repo.AddLinks(ctx, f.owner, id, []LinkInput{{SkillID: ptr(f.sqlSkill), Reason: "ещё раз"}})
		require.NoError(t, err)
		assert.Len(t, again.Matches, 2, "the new proposal is kept")
		assert.Len(t, again.Skills, 1, "the confirmed link is reused, not duplicated")
		assert.Equal(t, ev.Skills[0].MatchID, again.Skills[0].MatchID)
	})

	t.Run("editing keeps the original proposal: who, confidence, reason", func(t *testing.T) {
		id := insertSuggested(t, pool, f, "suggest-edit")
		orig, err := repo.Get(ctx, f.owner, id)
		require.NoError(t, err)

		fields := orig.Fields
		fields.Title = "исправлено при принятии"
		ev, err := repo.Edit(ctx, f.owner, id, fields)
		require.NoError(t, err)
		assert.Equal(t, StatusEdited, ev.Status)
		assert.Equal(t, "ai_import", ev.Source, "source never changes on edit")
		assert.Equal(t, ptr("ai_import:suggest-edit"), ev.ExternalID, "external_id never changes on edit")
		require.Len(t, ev.Skills, 1, "accept with changes confirms the matches")

		fields.Title = "исправлено ещё раз"
		ev, err = repo.Edit(ctx, f.owner, id, fields)
		require.NoError(t, err)

		require.Len(t, ev.Matches, 1)
		assert.Equal(t, orig.Matches[0], ev.Matches[0], "the proposal never changes")
		assert.Equal(t, ptr(0.87), ev.Matches[0].Confidence)
		assert.Equal(t, "Агент нашёл SQL в PR", ev.Matches[0].Reason)
		assert.Equal(t, f.owner, ev.Matches[0].ProposedBy)
	})

	t.Run("reject declines a suggestion without links", func(t *testing.T) {
		ev, err := repo.Reject(ctx, f.owner, insertSuggested(t, pool, f, "suggest-reject"), "это не про меня")
		require.NoError(t, err)
		assert.Equal(t, StatusRejected, ev.Status)
		assert.Empty(t, ev.Skills)
	})

	t.Run("a suggested fact takes no links before the decision", func(t *testing.T) {
		_, err := repo.AddLinks(ctx, f.owner, insertSuggested(t, pool, f, "suggest-link"), []LinkInput{{SkillID: ptr(f.cacheSkill), Reason: "r"}})
		require.ErrorIs(t, err, ErrTransition)
	})

	t.Run("rejected is final", func(t *testing.T) {
		id := insertSuggested(t, pool, f, "final")
		ev, err := repo.Reject(ctx, f.owner, id, "")
		require.NoError(t, err)

		_, err = repo.Accept(ctx, f.owner, id)
		require.ErrorIs(t, err, ErrTransition)
		fields := ev.Fields
		fields.Title = "x"
		_, err = repo.Edit(ctx, f.owner, id, fields)
		require.ErrorIs(t, err, ErrTransition)
		_, err = repo.Withdraw(ctx, f.owner, id, "")
		require.ErrorIs(t, err, ErrTransition)
		_, err = repo.AddLinks(ctx, f.owner, id, []LinkInput{{SkillID: ptr(f.cacheSkill), Reason: "r"}})
		require.ErrorIs(t, err, ErrTransition)
	})

	t.Run("every status change is audited with actor, time, old and new values", func(t *testing.T) {
		ev, _, err := repo.Create(ctx, f.owner, f.manual("audited"))
		require.NoError(t, err)

		fields := ev.Fields
		fields.Title = "audited v2"
		_, err = repo.Edit(ctx, f.owner, ev.ID, fields)
		require.NoError(t, err)
		_, err = repo.Withdraw(ctx, f.owner, ev.ID, "дубль")
		require.NoError(t, err)

		a := audits(t, pool, ev.ID)
		require.Len(t, a, 3)
		assert.Equal(t, []string{"evidence.create", "evidence.edit", "evidence.withdraw"}, []string{a[0].Action, a[1].Action, a[2].Action})
		for _, r := range a {
			assert.Equal(t, &f.owner, r.Actor)
			assert.False(t, r.At.IsZero())
		}
		assert.Equal(t, change{From: "accepted", To: "edited"}, a[1].Changes["status"])
		assert.Equal(t, change{From: "audited", To: "audited v2"}, a[1].Changes["title"])
		assert.Equal(t, change{From: "edited", To: "rejected"}, a[2].Changes["status"])
		assert.Equal(t, ptr("дубль"), a[2].Reason)
	})

	t.Run("concurrent partial edits both survive", func(t *testing.T) {
		ev, _, err := repo.Create(ctx, f.owner, f.manualFor("race"))
		require.NoError(t, err)

		inside, release := make(chan struct{}), make(chan struct{})
		firstDone := make(chan error, 1)
		go func() {
			_, err := repo.EditFunc(ctx, f.owner, ev.ID, func(cur Fields) (Fields, error) {
				close(inside) // the row is locked now
				<-release
				cur.Title = "title from A"
				return cur, nil
			})
			firstDone <- err
		}()
		<-inside

		secondDone := make(chan error, 1)
		go func() {
			_, err := repo.EditFunc(ctx, f.owner, ev.ID, func(cur Fields) (Fields, error) {
				cur.Description = ptr("description from B")
				return cur, nil
			})
			secondDone <- err
		}()
		time.Sleep(100 * time.Millisecond) // B is now waiting for A's row lock
		close(release)
		require.NoError(t, <-firstDone)
		require.NoError(t, <-secondDone)

		got, err := repo.Get(ctx, f.owner, ev.ID)
		require.NoError(t, err)
		assert.Equal(t, "title from A", got.Title, "B must not bring back the old title")
		assert.Equal(t, ptr("description from B"), got.Description)
	})

	t.Run("edit without changes is rejected", func(t *testing.T) {
		ev, _, err := repo.Create(ctx, f.owner, f.manual("same"))
		require.NoError(t, err)
		_, err = repo.Edit(ctx, f.owner, ev.ID, ev.Fields)
		require.ErrorIs(t, err, ErrInvalid)
	})

	t.Run("another user's fact is not found for read, edit and delete", func(t *testing.T) {
		ev, _, err := repo.Create(ctx, f.owner, f.manual("private"))
		require.NoError(t, err)

		_, err = repo.Get(ctx, f.other, ev.ID)
		require.ErrorIs(t, err, ErrNotFound)
		fields := ev.Fields
		fields.Title = "hacked"
		_, err = repo.Edit(ctx, f.other, ev.ID, fields)
		require.ErrorIs(t, err, ErrNotFound)
		_, err = repo.Withdraw(ctx, f.other, ev.ID, "")
		require.ErrorIs(t, err, ErrNotFound)
		require.ErrorIs(t, repo.Delete(ctx, f.other, ev.ID), ErrNotFound)

		_, err = repo.Get(ctx, f.owner, ev.ID)
		require.NoError(t, err, "the fact is still there")
	})

	t.Run("a suggested fact is deleted with its matches, the audit stays", func(t *testing.T) {
		id := insertSuggested(t, pool, f, "junk")

		require.NoError(t, repo.Delete(ctx, f.owner, id))
		_, err := repo.Get(ctx, f.owner, id)
		require.ErrorIs(t, err, ErrNotFound)
		assert.Zero(t, countRows(t, pool, `SELECT count(*) FROM evidence_match WHERE evidence_id = $1`, id))

		a := audits(t, pool, id)
		require.Len(t, a, 1)
		assert.Equal(t, "evidence.delete", a[0].Action)
		assert.Equal(t, &f.owner, a[0].Actor)
		assert.Equal(t, change{From: "suggested", To: nil}, a[0].Changes["status"])
	})

	t.Run("deleting frees external_id, rejecting keeps it", func(t *testing.T) {
		// Review of #69: an agent's junk should be rejected, not deleted, or the next
		// import brings it back. The import is a separate task, so a manual create with
		// the same external_id stands in for it here.
		deleted := insertSuggested(t, pool, f, "comes-back")
		require.NoError(t, repo.Delete(ctx, f.owner, deleted))
		again, created, err := repo.Create(ctx, f.owner, f.manualWithExternalID("comes-back", "ai_import", "ai_import:comes-back"))
		require.NoError(t, err)
		assert.True(t, created, "a deleted suggestion leaves its external_id free")
		assert.NotEqual(t, deleted, again.ID)

		rejected := insertSuggested(t, pool, f, "stays-away")
		_, err = repo.Reject(ctx, f.owner, rejected, "мусор")
		require.NoError(t, err)
		dup, created, err := repo.Create(ctx, f.owner, f.manualWithExternalID("stays-away", "ai_import", "ai_import:stays-away"))
		require.NoError(t, err)
		assert.False(t, created, "a rejected suggestion keeps its external_id")
		assert.Equal(t, rejected, dup.ID)
		assert.Equal(t, StatusRejected, dup.Status)
	})

	t.Run("accepted, edited and rejected facts are never deleted", func(t *testing.T) {
		accepted, _, err := repo.Create(ctx, f.owner, f.manualFor("keep-accepted", LinkInput{RequirementID: ptr(f.sqlReq), TrackID: ptr(f.ownerTrack), Reason: "r"}))
		require.NoError(t, err)

		fields := accepted.Fields
		fields.Title = "keep-edited"
		edited, _, err := repo.Create(ctx, f.owner, f.manualFor("keep-edited-src"))
		require.NoError(t, err)
		edited, err = repo.Edit(ctx, f.owner, edited.ID, fields)
		require.NoError(t, err)

		rejected, err := repo.Reject(ctx, f.owner, insertSuggested(t, pool, f, "keep-rejected"), "")
		require.NoError(t, err)

		for _, ev := range []Evidence{accepted, edited, rejected} {
			t.Run(string(ev.Status), func(t *testing.T) {
				require.ErrorIs(t, repo.Delete(ctx, f.owner, ev.ID), ErrTransition)
				got, err := repo.Get(ctx, f.owner, ev.ID)
				require.NoError(t, err, "the fact stays")
				assert.Equal(t, ev.Status, got.Status)
			})
		}
	})

	t.Run("filters by skill and status return only matching facts, with pagination", func(t *testing.T) {
		user := startFresh(t, pool, f)
		viaSkill, _, err := repo.Create(ctx, user, f.manualFor("cache-direct", LinkInput{SkillID: ptr(f.cacheSkill), Reason: "r"}))
		require.NoError(t, err)
		viaReq, _, err := repo.Create(ctx, user, f.manualFor("cache-req", LinkInput{RequirementID: ptr(f.cacheReq), TrackID: ptr(trackOf(t, pool, user)), Reason: "r"}))
		require.NoError(t, err)
		sqlOnly, _, err := repo.Create(ctx, user, f.manualFor("sql-only", LinkInput{SkillID: ptr(f.sqlSkill), Reason: "r"}))
		require.NoError(t, err)
		_, err = repo.Withdraw(ctx, user, sqlOnly.ID, "")
		require.NoError(t, err)

		page, err := repo.List(ctx, user, Filter{SkillID: ptr(f.cacheSkill)})
		require.NoError(t, err)
		assert.ElementsMatch(t, []uuid.UUID{viaSkill.ID, viaReq.ID}, ids(page.Items))
		assert.Nil(t, page.Next)

		rejected, err := repo.List(ctx, user, Filter{Statuses: []Status{StatusRejected}})
		require.NoError(t, err)
		assert.Equal(t, []uuid.UUID{sqlOnly.ID}, ids(rejected.Items))

		both, err := repo.List(ctx, user, Filter{SkillID: ptr(f.sqlSkill), Statuses: []Status{StatusAccepted}})
		require.NoError(t, err)
		assert.Empty(t, both.Items, "the sql fact is rejected, not accepted")

		all, err := repo.List(ctx, user, Filter{})
		require.NoError(t, err)
		assert.Len(t, all.Items, 3)

		first, err := repo.List(ctx, user, Filter{Limit: 2})
		require.NoError(t, err)
		require.Len(t, first.Items, 2)
		require.NotNil(t, first.Next)
		second, err := repo.List(ctx, user, Filter{Limit: 2, After: first.Next})
		require.NoError(t, err)
		require.Len(t, second.Items, 1)
		assert.Nil(t, second.Next)
		assert.ElementsMatch(t, ids(all.Items), append(ids(first.Items), ids(second.Items)...))
	})

	t.Run("a skill with evidence cannot be deleted and facts survive", func(t *testing.T) {
		// A skill outside any matrix, so only the evidence link can block the delete.
		lonely := uuid.New()
		_, err := pool.Exec(ctx, `
			INSERT INTO skills (id, key, name, category_id, scope, active)
			SELECT $1, 'lonely', 'Lonely', category_id, 'system', true FROM skills WHERE id = $2`, lonely, f.sqlSkill)
		require.NoError(t, err)

		ev, _, err := repo.Create(ctx, f.owner, f.manual("keeps-skill", LinkInput{SkillID: ptr(lonely), Reason: "r"}))
		require.NoError(t, err)

		_, err = pool.Exec(ctx, `DELETE FROM skills WHERE id = $1`, lonely)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "evidence_")

		got, err := repo.Get(ctx, f.owner, ev.ID)
		require.NoError(t, err)
		assert.Len(t, got.Skills, 1)
	})
}

// startFresh gives the list test its own user, so earlier steps do not leak into counts.
func startFresh(t *testing.T, pool *pgxpool.Pool, f fixture) uuid.UUID {
	t.Helper()
	ctx := context.Background()

	user := uuid.New()
	_, err := pool.Exec(ctx, `INSERT INTO users (id, display_name) VALUES ($1, 'Lister')`, user)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `
		INSERT INTO user_matrices (user_id, matrix_version_id, current_level_id, target_level_id)
		SELECT $1, matrix_version_id, current_level_id, target_level_id FROM user_matrices WHERE id = $2`,
		user, f.ownerTrack)
	require.NoError(t, err)
	return user
}

func trackOf(t *testing.T, pool *pgxpool.Pool, user uuid.UUID) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	require.NoError(t, pool.QueryRow(context.Background(), `SELECT id FROM user_matrices WHERE user_id = $1`, user).Scan(&id))
	return id
}

func ids(items []Evidence) []uuid.UUID {
	out := make([]uuid.UUID, len(items))
	for i, e := range items {
		out[i] = e.ID
	}
	return out
}
