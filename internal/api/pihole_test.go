package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dtavana/personal-website/internal/api"
	"github.com/dtavana/personal-website/internal/pihole"
)

func newMockPiholeServer(t *testing.T, status int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/auth" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"session": map[string]any{
					"valid":    true,
					"sid":      "super-secret-sid",
					"validity": 300,
				},
			})
			return
		}
		if r.Header.Get("X-FTL-SID") != "super-secret-sid" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if status != http.StatusOK {
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "upstream boom"})
			return
		}
		switch r.URL.Path {
		case "/api/stats/summary":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"queries": map[string]any{
					"total":           1000,
					"blocked":         250,
					"percent_blocked": 25.0,
				},
				"clients": map[string]any{
					"active": 12,
					"total":  18,
				},
				"gravity": map[string]any{
					"domains_being_blocked": 120000,
				},
			})
		case "/api/dns/blocking":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"blocking": "enabled",
			})
		case "/api/stats/top_domains":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"domains": []map[string]any{
					{"domain": "telemetry.example.com", "count": 99},
				},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestPiholeRouteNotExposedPublicly(t *testing.T) {
	srv := newMockPiholeServer(t, http.StatusOK)
	client, err := pihole.NewClient(pihole.Config{
		BaseURL:  srv.URL,
		Password: "secret-password",
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	cfg := newTestConfig(t)
	cfg.Pihole = client

	r := api.NewPublicRouter(cfg)
	for _, path := range []string{"/api/v1/pihole/summary", "/internal/api/v1/pihole/summary"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("public GET %s: got %d, want 404", path, rec.Code)
		}
	}
}

func TestInternalPiholeSummaryRequiresAuth(t *testing.T) {
	r := api.NewInternalRouter(newTestConfig(t))

	req := httptest.NewRequest(http.MethodGet, "/internal/api/v1/pihole/summary", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("missing token: got %d, want 401", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/internal/api/v1/pihole/summary", nil)
	req.Header.Set("Authorization", "Bearer wrong")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("wrong token: got %d, want 401", rec.Code)
	}
}

func TestInternalPiholeSummaryUnconfiguredReturns503(t *testing.T) {
	cfg := newTestConfig(t)
	cfg.Pihole = nil
	r := api.NewInternalRouter(cfg)

	req := httptest.NewRequest(http.MethodGet, "/internal/api/v1/pihole/summary", nil)
	req.Header.Set("Authorization", "Bearer "+testInternalToken)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("unconfigured pihole: got %d, want 503 (body: %s)", rec.Code, rec.Body.String())
	}
}

func TestInternalPiholeSummaryHappyPathAndCaching(t *testing.T) {
	srv := newMockPiholeServer(t, http.StatusOK)
	client, err := pihole.NewClient(pihole.Config{
		BaseURL:  srv.URL,
		Password: "secret-password",
		CacheTTL: 30 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	cfg := newTestConfig(t)
	cfg.Pihole = client
	r := api.NewInternalRouter(cfg)

	req := httptest.NewRequest(http.MethodGet, "/internal/api/v1/pihole/summary", nil)
	req.Header.Set("Authorization", "Bearer "+testInternalToken)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("first summary: got %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "super-secret-sid") || strings.Contains(rec.Body.String(), "secret-password") {
		t.Fatalf("response leaked credentials: %s", rec.Body.String())
	}
	var first pihole.Summary
	if err := json.Unmarshal(rec.Body.Bytes(), &first); err != nil {
		t.Fatalf("decode summary: %v", err)
	}
	if first.Cached || !first.BlockingEnabled || first.QueriesTotal != 1000 || first.QueriesBlocked != 250 {
		t.Errorf("unexpected first summary: %+v", first)
	}

	req = httptest.NewRequest(http.MethodGet, "/internal/api/v1/pihole/summary", nil)
	req.Header.Set("Authorization", "Bearer "+testInternalToken)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("second summary: got %d, want 200", rec.Code)
	}
	var second pihole.Summary
	if err := json.Unmarshal(rec.Body.Bytes(), &second); err != nil {
		t.Fatalf("decode second summary: %v", err)
	}
	if !second.Cached {
		t.Errorf("expected second summary to be cached")
	}
}

func TestInternalPiholeSummaryUpstreamErrorReturns502(t *testing.T) {
	srv := newMockPiholeServer(t, http.StatusInternalServerError)
	client, err := pihole.NewClient(pihole.Config{
		BaseURL:  srv.URL,
		Password: "secret-password",
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	cfg := newTestConfig(t)
	cfg.Pihole = client
	r := api.NewInternalRouter(cfg)

	req := httptest.NewRequest(http.MethodGet, "/internal/api/v1/pihole/summary", nil)
	req.Header.Set("Authorization", "Bearer "+testInternalToken)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Errorf("upstream 500: got %d, want 502 (body: %s)", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "super-secret-sid") || strings.Contains(rec.Body.String(), "secret-password") {
		t.Errorf("error body leaked credentials: %s", rec.Body.String())
	}
}
