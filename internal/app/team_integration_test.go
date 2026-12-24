package app

import (
	"encoding/json"
	"html"
	"net/http"
	"regexp"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/Screener-masterskaya/Screener_backend/internal/api/gen"
	"github.com/Screener-masterskaya/Screener_backend/internal/assessment"
	demoseed "github.com/Screener-masterskaya/Screener_backend/internal/demo/seed"
)

func testManagerTeam(t *testing.T, pool *pgxpool.Pool, base string, visitAs func(*testing.T, string) *http.Client) {
	ctx := t.Context()
	manager := visitAs(t, "demo-manager")
	employee := visitAs(t, "demo-dev")
	const api = "/api/v1/manager/team"
	const page = "/manager/team"
	get := func(client *http.Client, path string, status int) string {
		t.Helper()
		return string(requestReport(t, client, http.MethodGet, base+path, nil, status))
	}
	for _, path := range []string{api, page} {
		get(employee, path, 403)
	}
	other := uuid.New()
	_, err := pool.Exec(ctx, "INSERT INTO users (id,display_name,role) VALUES ($1,'Другой руководитель','manager')", other)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, "INSERT INTO users (display_name,manager_id) VALUES ('Чужой сотрудник',$1)", other)
	require.NoError(t, err)
	read := func(query string) gen.ManagerTeamPage {
		t.Helper()
		body := get(manager, api+query, 200)
		require.NotContains(t, body, "Чужой сотрудник")
		require.NotContains(t, body, "criterion_text")
		var result gen.ManagerTeamPage
		require.NoError(t, json.Unmarshal([]byte(body), &result))
		return result
	}
	team := read("")
	require.Len(t, team.Items, 5)
	require.Nil(t, team.NextCursor)
	dev := demoseed.UserID("demo-dev")
	track := demoseed.TrackID("demo-dev", "backend")
	teamHTML := get(manager, page, 200)
	require.NotContains(t, teamHTML, "Чужой сотрудник")
	require.Contains(t, teamHTML, "Заполнен")
	require.Contains(t, teamHTML, ">Нет<")
	require.Contains(t, get(manager, "/", 200), `href="/manager/team"`)
	links := regexp.MustCompile(`href="(/manager/team/[^"]+)"`).FindAllStringSubmatch(teamHTML, -1)
	require.Len(t, links, len(team.Items))
	for _, link := range links {
		path := html.UnescapeString(link[1])
		card := get(manager, path, http.StatusOK)
		require.Contains(t, card, "Карточка сотрудника")
		get(manager, "/api/v1"+path, http.StatusOK)
	}
	var found bool
	for _, member := range team.Items {
		link := page + "/" + member.UserId.String()
		if member.UserId == dev {
			found = true
			require.True(t, member.ReportFilled)
			require.NotNil(t, member.LastAssessmentAt)
			require.Contains(t, teamHTML, member.LastAssessmentAt.UTC().Format("02.01.2006"))
			require.Contains(t, teamHTML, link+"?period_from=")
			require.Contains(t, teamHTML, "&amp;track_id="+track.String())
			continue
		}
		require.False(t, member.ReportFilled)
		require.Nil(t, member.LastAssessmentAt)
		require.Contains(t, teamHTML, `href="`+link+`"`)
	}
	require.True(t, found)
	first := read("?limit=2")
	require.Len(t, first.Items, 2)
	require.NotNil(t, first.NextCursor)
	next := read("?cursor=" + *first.NextCursor)
	require.Equal(t, team.Items, append(first.Items, next.Items...))
	get(manager, api+"?cursor=broken", 422)
	get(manager, api+"?limit=0", 422)

	// A zero is an answer. Removing it must restore the empty state.
	var period assessment.Period
	var requirement uuid.UUID
	require.NoError(t, pool.QueryRow(ctx, `
    SELECT a.period_from,a.period_to,i.requirement_id FROM assessments a
    JOIN assessment_items i ON i.assessment_id=a.id WHERE a.user_matrix_id=$1 LIMIT 1`, track).Scan(&period.From, &period.To, &requirement))
	_, err = pool.Exec(ctx, `UPDATE assessment_items SET score=NULL
 WHERE assessment_id IN (SELECT id FROM assessments WHERE user_matrix_id=$1)`, track)
	require.NoError(t, err)
	repo := assessment.NewRepository(pool)
	save := func(score *int, comment string) *time.Time {
		t.Helper()
		_, err := repo.Save(ctx, dev, track, period, []assessment.Answer{{RequirementID: requirement, Score: score, Comment: comment}})
		require.NoError(t, err)
		for _, member := range read("").Items {
			if member.UserId == dev {
				require.Equal(t, score != nil, member.ReportFilled)
				return member.LastAssessmentAt
			}
		}
		t.Fatal("missing employee")
		return nil
	}
	zero := 0
	stamp := save(&zero, "")
	require.NotNil(t, stamp)
	require.Equal(t, stamp, save(&zero, "Только комментарий"))
	one := 1
	changed := save(&one, "")
	require.NotNil(t, changed)
	require.True(t, changed.After(*stamp))
	require.Nil(t, save(nil, ""))
	_, err = pool.Exec(ctx, "UPDATE users SET manager_id=NULL WHERE manager_id=$1", demoseed.UserID("demo-manager"))
	require.NoError(t, err)
	require.JSONEq(t, `{"items":[],"next_cursor":null}`, get(manager, api, 200))
	require.Contains(t, get(manager, page, 200), "В команде пока нет сотрудников")
	require.Contains(t, get(manager, "/", 200), "В команде пока нет сотрудников")
}
