package assessment

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

var ErrTeamForbidden = errors.New("manager role required")

type TeamMember struct {
	ID               uuid.UUID
	Name             string
	ActiveTracks     int
	LastAssessmentAt *time.Time
	TrackID          *uuid.UUID
	PeriodFrom       *time.Time
	PeriodTo         *time.Time
}

type TeamFilter struct {
	AfterName string
	AfterID   uuid.UUID
	Limit     int // Zero returns all direct reports for the server-rendered page.
}

// ListTeam reads the role and direct reports in one snapshot. A manager with
// no matching members gets one empty row. An employee gets no rows at all.
func (s *Repository) ListTeam(ctx context.Context, viewer uuid.UUID, filter TeamFilter) ([]TeamMember, error) {
	afterID := uuid.NullUUID{UUID: filter.AfterID, Valid: filter.AfterID != uuid.Nil}
	rows, err := s.pool.Query(ctx, `
		SELECT member.id, member.display_name,
			   (SELECT count(*) FROM user_matrices t WHERE t.user_id = member.id AND t.status = 'active'),
			   latest.assessed_at, latest.track_id, latest.period_from, latest.period_to
		FROM users manager
		LEFT JOIN LATERAL (
			SELECT id, display_name FROM users
			WHERE manager_id = manager.id
			  AND ($2::uuid IS NULL OR (display_name, id) > ($3, $2))
			ORDER BY display_name, id
			LIMIT NULLIF($4::int, 0)
		) member ON true
		LEFT JOIN LATERAL (
			-- Existing reports and seed data only record the creation timestamp.
			SELECT t.id AS track_id, a.period_from, a.period_to,
				   COALESCE(max(i.scored_at), a.created_at) AS assessed_at
			FROM user_matrices t
			JOIN assessments a ON a.user_matrix_id = t.id
			JOIN assessment_items i ON i.assessment_id = a.id AND i.score IS NOT NULL
			WHERE t.user_id = member.id AND t.status = 'active'
			  AND a.type = 'self' AND a.status IN ('draft','submitted')
			GROUP BY t.id, a.id
			ORDER BY assessed_at DESC, a.id DESC
			LIMIT 1
		) latest ON true
		WHERE manager.id = $1 AND manager.role = 'manager'
		ORDER BY member.display_name, member.id`, viewer, afterID, filter.AfterName, filter.Limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var members []TeamMember
	for rows.Next() {
		var member TeamMember
		var id *uuid.UUID
		var name *string
		if err := rows.Scan(&id, &name, &member.ActiveTracks, &member.LastAssessmentAt, &member.TrackID, &member.PeriodFrom, &member.PeriodTo); err != nil {
			return nil, err
		}
		if id == nil {
			return []TeamMember{}, nil
		}
		member.ID, member.Name = *id, *name
		members = append(members, member)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if members == nil {
		return nil, ErrTeamForbidden
	}
	return members, nil
}
