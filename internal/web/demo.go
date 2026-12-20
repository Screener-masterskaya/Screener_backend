package web

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	demoseed "github.com/Screener-masterskaya/Screener_backend/internal/demo/seed"
	"github.com/Screener-masterskaya/Screener_backend/internal/demosession"
)

type demoUserOption struct {
	Label  string
	Action string
	Active bool
}

func (h *Handler) demoEnabled() bool {
	return h.demoMode && h.demoStore != nil
}

func (h *Handler) demoSwitch(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	userID, err := uuid.Parse(chi.URLParam(r, "user_id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	cookie, err := demosession.SwitchUser(r, h.demoStore, userID, h.secureCookies)

	if errors.Is(err, demosession.ErrDemoUserNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, cookie)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (h *Handler) demoUsersFor(r *http.Request) []demoUserOption {
	if !h.demoEnabled() {
		return nil
	}

	currentID, ok := demosession.UserID(r.Context())
	users := demoseed.SwitchableUsers()

	result := make([]demoUserOption, 0, len(users))
	for _, user := range users {
		userID := demoseed.UserID(user.Key)
		var label string
		switch user.Key {
		case "demo-dev":
			label = "Программист"
		case "demo-manager":
			label = "Руководитель"
		default:
			continue
		}
		action := "/demo/switch/" + userID.String()
		active := ok && currentID == userID
		option := demoUserOption{
			Label:  label,
			Action: action,
			Active: active,
		}
		result = append(result, option)
	}
	return result
}
