package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/Screener-masterskaya/Screener_backend/internal/api/gen"
	"github.com/Screener-masterskaya/Screener_backend/internal/httpmw"
	"github.com/Screener-masterskaya/Screener_backend/internal/manager"
)

func (h *Handler) GetTeamMember(ctx context.Context, req gen.GetTeamMemberRequestObject) (gen.GetTeamMemberResponseObject, error) {
	var selection manager.Selection
	if req.Params.TrackId != nil {
		selection.TrackID = req.Params.TrackId.String()
	}
	if req.Params.Period != nil {
		selection.Quarter = *req.Params.Period
	}
	if req.Params.PeriodFrom != nil {
		selection.From = req.Params.PeriodFrom.Format(time.DateOnly)
	}
	if req.Params.PeriodTo != nil {
		selection.To = req.Params.PeriodTo.Format(time.DateOnly)
	}
	card, err := h.ReadCard(ctx, req.UserId, selection)
	switch {
	case errors.Is(err, manager.ErrInvalidSelection):
		return nil, badRequest(err.Error())
	case errors.Is(err, manager.ErrSessionRequired):
		return nil, &problemError{status: http.StatusUnauthorized, code: "session_required", title: "Session required"}
	case errors.Is(err, manager.ErrForbidden):
		return nil, &problemError{status: http.StatusForbidden, code: "forbidden", title: "Forbidden"}
	case errors.Is(err, manager.ErrNotFound):
		return nil, &problemError{status: http.StatusNotFound, code: "not_found", title: "Employee not found"}
	case err != nil:
		return nil, readError(err)
	}

	body := gen.TeamMemberCard{UserId: card.UserID, DisplayName: card.DisplayName, HasTrack: card.HasTrack, HasReport: card.HasReport}
	if card.Profile != nil {
		body.Profile = &gen.TeamMemberProfile{
			MaxLevel: card.Profile.MaxLevel,
			Groups:   make([]gen.TeamMemberProfileGroup, 0, len(card.Profile.Groups)),
		}
		for _, group := range card.Profile.Groups {
			body.Profile.Groups = append(body.Profile.Groups, gen.TeamMemberProfileGroup{
				Id: group.ID, Name: group.Name, Current: group.Current, Target: group.Target,
			})
		}
	}
	if card.Gaps != nil {
		gaps := make([]gen.SkillGap, len(card.Gaps))
		for i, g := range card.Gaps {
			gaps[i] = gen.SkillGap{SkillId: g.SkillID, SkillName: g.SkillName, Current: g.Current, Target: g.Target, Delta: g.Delta}
		}
		body.Gaps = &gaps
	}
	return gen.GetTeamMember200JSONResponse{
		Body: body, Headers: gen.GetTeamMember200ResponseHeaders{XRequestID: httpmw.RequestIDFromContext(ctx)},
	}, nil
}
