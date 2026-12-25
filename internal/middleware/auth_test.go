package middleware_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dtavana/personal-website/internal/middleware"
)

func TestBearerAuth(t *testing.T) {
	okHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	cases := []struct {
		name       string
		configured string
		header     string
		wantStatus int
	}{
		{"valid token", "secret-123", "Bearer secret-123", http.StatusOK},
		{"wrong token", "secret-123", "Bearer wrong", http.StatusUnauthorized},
		{"missing header", "secret-123", "", http.StatusUnauthorized},
		{"wrong scheme", "secret-123", "Basic secret-123", http.StatusUnauthorized},
		{"unconfigured token rejects all", "", "Bearer anything", http.StatusUnauthorized},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler := middleware.BearerAuth(tc.configured)(okHandler)
			req := httptest.NewRequest(http.MethodGet, "/api/v1/admin/ping", nil)
			if tc.header != "" {
				req.Header.Set("Authorization", tc.header)
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Errorf("got status %d, want %d", rec.Code, tc.wantStatus)
			}
		})
	}
}
