package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Screener-masterskaya/Screener_backend/internal/httpmw"
)

func TestAgentAuthMiddleware(t *testing.T) {
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	tests := []struct {
		name           string
		cfg            AgentAuthConfig
		required       []string
		authHeader     string
		wantStatus     int
		wantCode       string
		wantWWWAuthHdr bool
	}{
		{
			name:       "empty server token returns 503 unavailable",
			cfg:        AgentAuthConfig{Token: "", Scopes: []string{"matrix:read"}},
			required:   []string{"matrix:read"},
			authHeader: "Bearer scr_anything",
			wantStatus: http.StatusServiceUnavailable,
			wantCode:   "unavailable",
		},
		{
			name:           "missing authorization returns 401 with WWW-Authenticate",
			cfg:            AgentAuthConfig{Token: "scr_valid", Scopes: []string{"matrix:read"}},
			required:       []string{"matrix:read"},
			authHeader:     "",
			wantStatus:     http.StatusUnauthorized,
			wantCode:       "unauthenticated",
			wantWWWAuthHdr: true,
		},
		{
			name:           "token without scr_ prefix returns 401",
			cfg:            AgentAuthConfig{Token: "bad_prefix", Scopes: []string{"matrix:read"}},
			required:       []string{"matrix:read"},
			authHeader:     "Bearer bad_prefix",
			wantStatus:     http.StatusUnauthorized,
			wantCode:       "unauthenticated",
			wantWWWAuthHdr: true,
		},
		{
			name:           "wrong token of different length returns 401",
			cfg:            AgentAuthConfig{Token: "scr_valid_long_secret_token", Scopes: []string{"matrix:read"}},
			required:       []string{"matrix:read"},
			authHeader:     "Bearer scr_short",
			wantStatus:     http.StatusUnauthorized,
			wantCode:       "unauthenticated",
			wantWWWAuthHdr: true,
		},
		{
			name:       "missing required scope returns 403",
			cfg:        AgentAuthConfig{Token: "scr_valid", Scopes: []string{"matrix:read"}},
			required:   []string{"matrix:read", "evidence:read"},
			authHeader: "Bearer scr_valid",
			wantStatus: http.StatusForbidden,
			wantCode:   "insufficient_scope",
		},
		{
			name:       "valid token and scopes returns 200",
			cfg:        AgentAuthConfig{Token: "scr_valid", Scopes: []string{"matrix:read", "evidence:read"}},
			required:   []string{"matrix:read", "evidence:read"},
			authHeader: "Bearer scr_valid",
			wantStatus: http.StatusOK,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := httpmw.RequestID(agentAuthMiddleware(tt.cfg, tt.required...)(okHandler))
			req := httptest.NewRequest(http.MethodGet, "/api/v1/me/growth-context", nil)
			if tt.authHeader != "" {
				req.Header.Set("Authorization", tt.authHeader)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			reqID := rec.Header().Get(httpmw.HeaderRequestID)
			if reqID == "" {
				t.Fatal("missing X-Request-ID header")
			}

			if tt.wantWWWAuthHdr {
				if got := rec.Header().Get("WWW-Authenticate"); got != "Bearer" {
					t.Errorf("WWW-Authenticate = %q, want Bearer", got)
				}
			}

			if tt.wantCode != "" {
				if ct := rec.Header().Get("Content-Type"); ct != "application/problem+json" {
					t.Errorf("Content-Type = %q, want application/problem+json", ct)
				}
				var body agentProblemBody
				if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
					t.Fatalf("unmarshal problem: %v", err)
				}
				if body.Code != tt.wantCode {
					t.Errorf("code = %q, want %q", body.Code, tt.wantCode)
				}
				if body.RequestID != reqID {
					t.Errorf("body.request_id = %q, want %q", body.RequestID, reqID)
				}
			}
		})
	}
}
