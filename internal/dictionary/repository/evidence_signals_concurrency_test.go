package repository_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/model"
	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/repository"
	"github.com/Screener-masterskaya/Screener_backend/internal/dictionary/service"

	"github.com/jackc/pgerrcode"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// Приостанавливаем создание после сервисной проверки активности
// Остальные операции выполняет настоящий репозиторий
type pausedSignalRepository struct {
	service.Repository
	ready  chan struct{}
	resume chan struct{}
}

func (r *pausedSignalRepository) CreateEvidenceSignal(ctx context.Context, params model.CreateEvidenceSignalParams) (model.EvidenceSignal, error) {
	close(r.ready)
	select {
	case <-r.resume:
		return r.Repository.CreateEvidenceSignal(ctx, params)
	case <-ctx.Done():
		return model.EvidenceSignal{}, ctx.Err()
	}
}

func TestCreateSignalRechecksActivity(t *testing.T) {
	repo := repository.New(prepareTestDatabase(t))
	category := createCategory(t, repo)
	skill, err := repo.CreateSkill(t.Context(), skillParams(category.ID))
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	pause := &pausedSignalRepository{Repository: repo, ready: make(chan struct{}), resume: make(chan struct{})}
	svc := service.New(pause)
	done := make(chan error, 1)

	go func() {
		_, err := svc.CreateEvidenceSignal(ctx, model.CreateEvidenceSignalParams{
			SkillID: skill.ID, Description: "Оптимизирует запросы",
		})
		done <- err
	}()
	select {
	case <-pause.ready:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	require.NoError(t, repo.DeactivateSkill(ctx, skill.ID))
	close(pause.resume)
	require.ErrorIs(t, <-done, model.ErrSkillInactive)
	signals, err := repo.ListEvidenceSignalsBySkillID(ctx, skill.ID)
	require.NoError(t, err)
	require.Empty(t, signals)
}

// Приостанавливаем настоящий запрос перед вставкой сигнала
type pauseSignalInsert struct {
	ready  chan struct{}
	resume chan struct{}
}

func (p *pauseSignalInsert) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if strings.Contains(data.SQL, "INSERT INTO evidence_signals") {
		close(p.ready)
		select {
		case <-p.resume:
		case <-ctx.Done():
		}
	}
	return ctx
}

func (*pauseSignalInsert) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func TestDeactivationWaitsForSignalCommit(t *testing.T) {
	pool := prepareTestDatabase(t)
	repo := repository.New(pool)
	category := createCategory(t, repo)
	skill, err := repo.CreateSkill(t.Context(), skillParams(category.ID))
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	pause := &pauseSignalInsert{ready: make(chan struct{}), resume: make(chan struct{})}
	config := pool.Config()
	config.MaxConns = 2
	config.ConnConfig.Tracer = pause
	config.ConnConfig.RuntimeParams["lock_timeout"] = "100ms"
	concurrentPool, err := pgxpool.NewWithConfig(ctx, config)
	require.NoError(t, err)
	t.Cleanup(concurrentPool.Close)
	concurrentRepo := repository.New(concurrentPool)
	created := make(chan error, 1)

	go func() {
		_, err := concurrentRepo.CreateEvidenceSignal(ctx, model.CreateEvidenceSignalParams{
			SkillID: skill.ID, Description: "Оптимизирует запросы",
		})
		created <- err
	}()
	select {
	case <-pause.ready:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	// Ошибка lock_timeout подтверждает ожидание блокировки на стороне PostgreSQL
	err = concurrentRepo.DeactivateSkill(ctx, skill.ID)
	var lockErr *pgconn.PgError
	require.ErrorAs(t, err, &lockErr)
	require.Equal(t, pgerrcode.LockNotAvailable, lockErr.Code)

	close(pause.resume)
	require.NoError(t, <-created)
	require.NoError(t, repo.DeactivateSkill(ctx, skill.ID))
	read, err := repo.GetSkillByID(ctx, skill.ID)
	require.NoError(t, err)
	require.False(t, read.Active)
	signals, err := repo.ListEvidenceSignalsBySkillID(ctx, skill.ID)
	require.NoError(t, err)
	require.Len(t, signals, 1)
}
