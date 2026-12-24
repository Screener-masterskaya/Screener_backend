package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/Screener-masterskaya/Screener_backend/internal/api/gen"
	"github.com/Screener-masterskaya/Screener_backend/internal/assessment"
)

func (h assessmentHandler) team(w http.ResponseWriter, r *http.Request) {
	owner, err := h.owner(w, r)
	if err != nil {
		return
	}
	query := r.URL.Query()
	var requested *int
	if query.Has("limit") {
		value, err := strconv.Atoi(query.Get("limit"))
		if err != nil {
			writeProblem(w, r, badRequest("invalid limit"))
			return
		}
		requested = &value
	}
	limit, err := listLimit(requested)
	if err != nil {
		writeProblem(w, r, validationError("limit", "invalid_value", "limit must be positive"))
		return
	}
	fingerprint := filterFingerprint("manager-team", owner.String())
	filter := assessment.TeamFilter{Limit: limit + 1}
	if query.Has("cursor") {
		filter.AfterName, filter.AfterID, err = decodeCursor(query.Get("cursor"), fingerprint)
		if err != nil {
			writeProblem(w, r, invalidCursorError())
			return
		}
	}
	members, err := h.store.ListTeam(r.Context(), owner, filter)
	if errors.Is(err, assessment.ErrTeamForbidden) {
		writeAssessmentProblem(w, r, http.StatusForbidden, "forbidden", "manager role required")
		return
	}
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	var page gen.ManagerTeamPage
	if len(members) > limit {
		members = members[:limit]
		last := members[limit-1]
		cursor := encodeCursor(fingerprint, last.Name, last.ID)
		page.NextCursor = &cursor
	}
	page.Items = make([]gen.ManagerTeamMember, len(members))
	for i, member := range members {
		page.Items[i] = gen.ManagerTeamMember{
			UserId: member.ID, DisplayName: member.Name,
			LastAssessmentAt: member.LastAssessmentAt, ReportFilled: member.LastAssessmentAt != nil,
		}
	}
	writeAssessmentJSON(w, http.StatusOK, page)
}
