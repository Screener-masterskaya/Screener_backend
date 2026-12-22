// Package manager reads employee cards for direct managers.
package manager

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Screener-masterskaya/Screener_backend/internal/assessment"
	"github.com/Screener-masterskaya/Screener_backend/internal/profile"
)

var (
	ErrSessionRequired  = errors.New("session required")
	ErrForbidden        = errors.New("manager role required")
	ErrNotFound         = errors.New("employee not found")
	ErrInvalidSelection = errors.New("provide track_id and a quarter or both period dates")
)

type Card struct {
	UserID      uuid.UUID
	DisplayName string
	HasTrack    bool
	HasReport   bool
	Profile     *profile.Profile
	// nil means no comparison is available. An empty slice means no gaps.
	Gaps []SkillGap
}

// ReadCard takes the employee ID from the route. The viewer comes from the session.
type ReadCard func(context.Context, uuid.UUID, Selection) (Card, error)

// Selection uses the same explicit track and period as /api/v1/me/profile.
// The zero value requests the card without a particular report.
type Selection struct {
	TrackID, Quarter, From, To string
}

type rowQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// NewReader accepts a PostgreSQL pool or transaction and the session's ID lookup.
func NewReader(db rowQuerier, userID func(context.Context) (uuid.UUID, bool), readReport func(context.Context, uuid.UUID, uuid.UUID, assessment.Period) (assessment.Report, error)) ReadCard {
	return func(ctx context.Context, employeeID uuid.UUID, selection Selection) (Card, error) {
		viewer, ok := userID(ctx)
		if !ok || viewer == uuid.Nil {
			return Card{}, ErrSessionRequired
		}

		// Check the role even for an unknown employee. Only a direct report can
		// join the viewer row. Existence checks never select a track or period.
		var role string
		var name *string
		card := Card{UserID: employeeID}
		err := db.QueryRow(ctx, `
            SELECT viewer.role, employee.display_name,
                   EXISTS (SELECT 1 FROM user_matrices t
                           WHERE t.user_id = employee.id AND t.status = 'active'),
                   EXISTS (SELECT 1 FROM user_matrices t
                           JOIN assessments a ON a.user_matrix_id = t.id
                           WHERE t.user_id = employee.id AND t.status = 'active'
                             AND a.type = 'self' AND a.status IN ('draft', 'submitted'))
            FROM users viewer
            LEFT JOIN users employee ON viewer.role = 'manager'
                AND employee.manager_id = viewer.id AND employee.id = $2
            WHERE viewer.id = $1`, viewer, employeeID).
			Scan(&role, &name, &card.HasTrack, &card.HasReport)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return Card{}, ErrSessionRequired
		case err != nil:
			return Card{}, err
		case role != "manager":
			return Card{}, ErrForbidden
		case name == nil:
			return Card{}, ErrNotFound
		}
		card.DisplayName = *name
		if selection == (Selection{}) {
			return card, nil
		}
		track, trackErr := uuid.Parse(selection.TrackID)
		period, periodErr := assessment.ParsePeriod(selection.Quarter, selection.From, selection.To)
		if trackErr != nil || track == uuid.Nil || periodErr != nil {
			return Card{}, ErrInvalidSelection
		}
		report, err := readReport(ctx, employeeID, track, period)
		if errors.Is(err, assessment.ErrNotFound) {
			return Card{}, ErrNotFound
		}
		if err != nil {
			return Card{}, err
		}
		card.HasTrack = true
		card.HasReport = report.ID != uuid.Nil
		view, err := profile.FromReport(report)
		if err != nil {
			return Card{}, err
		}
		card.Profile = &view
		if card.HasReport {
			card.Gaps = SkillGaps(report)
		}
		return card, nil
	}
}
