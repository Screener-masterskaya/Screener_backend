package assessment

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Overview contains the owner's active tracks and a summary of their direct reports.
type Overview struct {
	Tracks []TrackSummary
	Team   []TeamMember
}

type TrackSummary struct {
	ID           uuid.UUID
	Name         string
	CurrentLevel string
	TargetLevel  string
	HasReport    bool
	Answered     int
	Total        int
}

// DemoOverview reads the same self-assessment as readReport, without creating
// a draft or loading individual answers for the home page.
func (s *Repository) DemoOverview(ctx context.Context, owner uuid.UUID, period Period) (Overview, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT um.id, m.name, cur.name AS current_level, target.name AS target_level,
		       a.id IS NOT NULL AS has_report, count(*) FILTER (WHERE i.status <> 'unassessed') AS answered, count(i.assessment_id) AS total
		FROM user_matrices um
		JOIN matrix_versions v ON v.id = um.matrix_version_id
		JOIN matrices m ON m.id = v.matrix_id
		JOIN levels cur ON cur.id = um.current_level_id
		JOIN levels target ON target.id = um.target_level_id
		LEFT JOIN LATERAL (
			SELECT id FROM assessments
			WHERE user_matrix_id = um.id AND type = 'self' AND period_from = $2 AND period_to = $3
			  AND status IN ('draft', 'submitted')
			ORDER BY (status = 'draft') DESC, created_at DESC, id DESC LIMIT 1
		) a ON true
		LEFT JOIN assessment_items i ON i.assessment_id = a.id
		WHERE um.user_id = $1 AND um.status = 'active'
		GROUP BY um.id, m.name, cur.name, target.name, a.id
		ORDER BY m.name, um.id`, owner, period.From, period.To)
	if err != nil {
		return Overview{}, err
	}
	tracks, err := pgx.CollectRows(rows, pgx.RowToStructByName[TrackSummary])
	if err != nil {
		return Overview{}, err
	}

	team, err := s.ListTeam(ctx, owner, TeamFilter{})
	if err != nil && !errors.Is(err, ErrTeamForbidden) {
		return Overview{}, err
	}
	return Overview{Tracks: tracks, Team: team}, nil
}
