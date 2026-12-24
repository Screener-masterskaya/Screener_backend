package agent

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Pagination limits for evidence items in GET /api/v1/me/growth-context.
const (
	DefaultLimit = 50
	MaxLimit     = 200
)

// Service orchestrates external Agent API operations.
type Service struct {
	store          Store
	idempotency    IdempotencyStore
	configuredUser uuid.UUID
}

// NewService creates an Agent API service.
func NewService(store Store, idempotency IdempotencyStore, configuredUser uuid.UUID) *Service {
	return &Service{
		store:          store,
		idempotency:    idempotency,
		configuredUser: configuredUser,
	}
}

// ResolveOwner returns the verified owner user ID for the configured agent token.
func (s *Service) ResolveOwner(ctx context.Context) (uuid.UUID, error) {
	return s.store.ResolveOwner(ctx, s.configuredUser)
}

// GetGrowthContext loads the growth context for the owner's active track.
func (s *Service) GetGrowthContext(ctx context.Context, query GrowthContextQuery) (GrowthContext, error) {
	if query.OwnerUserID == uuid.Nil {
		ownerID, err := s.ResolveOwner(ctx)
		if err != nil {
			return GrowthContext{}, err
		}
		query.OwnerUserID = ownerID
	}

	if query.Limit <= 0 {
		query.Limit = DefaultLimit
	}
	if query.Limit > MaxLimit {
		query.Limit = MaxLimit
	}

	if query.UserMatrixID == nil {
		tracks, err := s.store.ListActiveTracks(ctx, query.OwnerUserID)
		if err != nil {
			return GrowthContext{}, fmt.Errorf("list active tracks: %w", err)
		}
		switch len(tracks) {
		case 0:
			return GrowthContext{}, ErrTrackNotFound
		case 1:
			id := tracks[0].ID
			query.UserMatrixID = &id
		default:
			return GrowthContext{}, &MultipleTracksError{Tracks: tracks}
		}
	}

	if query.ResolveCursor != nil {
		cur, err := query.ResolveCursor(*query.UserMatrixID)
		if err != nil {
			return GrowthContext{}, err
		}
		query.Cursor = cur
	}

	return s.store.LoadGrowthContext(ctx, query)
}

// Idempotency returns the idempotency store used for batch imports.
func (s *Service) Idempotency() IdempotencyStore {
	return s.idempotency
}

// Store returns the underlying data store.
func (s *Service) Store() Store {
	return s.store
}

// FormatQuarter returns "YYYY-QN" if from..to matches an exact calendar quarter, or nil otherwise.
func FormatQuarter(from, to time.Time) *string {
	f := from.UTC()
	t := to.UTC()
	if f.Day() != 1 || (f.Month()-1)%3 != 0 {
		return nil
	}
	quarterEnd := f.AddDate(0, 3, -1)
	if t.Year() != quarterEnd.Year() || t.Month() != quarterEnd.Month() || t.Day() != quarterEnd.Day() {
		return nil
	}
	q := (int(f.Month())-1)/3 + 1
	res := fmt.Sprintf("%04d-Q%d", f.Year(), q)
	return &res
}
