package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/Screener-masterskaya/Screener_backend/internal/api/gen"
	"github.com/Screener-masterskaya/Screener_backend/internal/httpmw"
)

const agentTokenPrefix = "scr_"

// AgentAuthConfig configures bearer token verification for the external Agent API.
type AgentAuthConfig struct {
	Token  string
	Scopes []string
}

type agentProblemBody struct {
	Type            string           `json:"type"`
	Title           string           `json:"title"`
	Status          int              `json:"status"`
	Detail          string           `json:"detail,omitempty"`
	Instance        string           `json:"instance,omitempty"`
	Code            string           `json:"code"`
	RequestID       string           `json:"request_id"`
	Errors          []gen.FieldError `json:"errors,omitempty"`
	AvailableTracks []TrackChoice    `json:"available_tracks,omitempty"`
}

// TrackChoice describes an active track returned in 422 when the user must choose one.
type TrackChoice struct {
	ID               string `json:"id"`
	MatrixName       string `json:"matrix_name"`
	CurrentLevelName string `json:"current_level_name"`
	TargetLevelName  string `json:"target_level_name"`
}

type agentProblemError struct {
	status          int
	code            string
	title           string
	detail          string
	fields          []gen.FieldError
	availableTracks []TrackChoice
	headers         map[string]string
}

func writeAgentProblem(w http.ResponseWriter, r *http.Request, problem agentProblemError) {
	for k, v := range problem.headers {
		w.Header().Set(k, v)
	}

	body := buildAgentProblemBody(w, r, problem)

	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(problem.status)
	_ = json.NewEncoder(w).Encode(body)
}

func buildAgentProblemBody(w http.ResponseWriter, r *http.Request, problem agentProblemError) agentProblemBody {
	reqID := httpmw.RequestIDFromContext(r.Context())
	if reqID == "" {
		reqID = w.Header().Get(httpmw.HeaderRequestID)
	}

	return agentProblemBody{
		Type:            problemType(problem.code),
		Title:           problem.title,
		Status:          problem.status,
		Detail:          problem.detail,
		Instance:        r.URL.Path,
		Code:            problem.code,
		RequestID:       reqID,
		Errors:          problem.fields,
		AvailableTracks: problem.availableTracks,
	}
}

func writeAgentJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

// agentAuthMiddleware enforces AGENT_TOKEN availability, scr_ bearer token match, and required scopes.
func agentAuthMiddleware(cfg AgentAuthConfig, requiredScopes ...string) func(http.Handler) http.Handler {
	scopeSet := make(map[string]struct{}, len(cfg.Scopes))
	for _, s := range cfg.Scopes {
		scopeSet[s] = struct{}{}
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if cfg.Token == "" {
				writeAgentProblem(w, r, agentProblemError{
					status: http.StatusServiceUnavailable,
					code:   "unavailable",
					title:  "Service unavailable",
					detail: "agent API is not configured",
				})
				return
			}

			token, ok := parseBearerToken(r.Header.Get("Authorization"))
			if !ok || !strings.HasPrefix(token, agentTokenPrefix) || !constantTimeTokenEqual(token, cfg.Token) {
				writeAgentProblem(w, r, agentProblemError{
					status:  http.StatusUnauthorized,
					code:    "unauthenticated",
					title:   "Authentication required",
					detail:  "missing or invalid agent bearer token",
					headers: map[string]string{"WWW-Authenticate": "Bearer"},
				})
				return
			}

			for _, reqScope := range requiredScopes {
				if _, exists := scopeSet[reqScope]; !exists {
					writeAgentProblem(w, r, agentProblemError{
						status: http.StatusForbidden,
						code:   "insufficient_scope",
						title:  "Forbidden",
						detail: "agent token is missing required scope: " + reqScope,
					})
					return
				}
			}

			next.ServeHTTP(w, r)
		})
	}
}

func constantTimeTokenEqual(a, b string) bool {
	if !strings.HasPrefix(b, agentTokenPrefix) {
		return false
	}
	ha := sha256.Sum256([]byte(a))
	hb := sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(ha[:], hb[:]) == 1
}

func parseBearerToken(header string) (string, bool) {
	scheme, token, found := strings.Cut(strings.TrimSpace(header), " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return "", false
	}
	return token, true
}
