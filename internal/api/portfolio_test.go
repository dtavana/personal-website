package api_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	rootcontent "github.com/dtavana/personal-website/content"
	"github.com/dtavana/personal-website/internal/api"
	"github.com/dtavana/personal-website/internal/content"
	"github.com/dtavana/personal-website/internal/store"
)

const testInternalToken = "test-internal-token"

func newTestConfig(t *testing.T) api.Config {
	t.Helper()
	portfolio, err := content.Load(rootcontent.FS)
	if err != nil {
		t.Fatalf("load content: %v", err)
	}
	static := fstest.MapFS{
		"index.html":          &fstest.MapFile{Data: []byte("<html>home</html>")},
		"projects/index.html": &fstest.MapFile{Data: []byte("<html>projects</html>")},
		"404.html":            &fstest.MapFile{Data: []byte("<html>not found</html>")},
	}
	return api.Config{
		Version:          "test",
		InternalAPIToken: testInternalToken,
		Portfolio:        portfolio,
		Store:            store.NewMemoryStore(),
		Logger:           slog.New(slog.NewTextHandler(io.Discard, nil)),
		StaticFS:         static,
	}
}

func TestPublicRouterIsolation(t *testing.T) {
	r := api.NewPublicRouter(newTestConfig(t))

	cases := []struct {
		path       string
		wantStatus int
	}{
		{"/api/v1/health", http.StatusOK},
		{"/api/docs", http.StatusOK},
		{"/api/openapi.json", http.StatusOK},
		{"/", http.StatusOK},
		{"/projects", http.StatusOK},
		{"/missing-page", http.StatusNotFound},
		// Portfolio routes must NOT be exposed publicly under either prefix.
		{"/api/v1/profile", http.StatusNotFound},
		{"/api/v1/experience", http.StatusNotFound},
		{"/api/v1/education", http.StatusNotFound},
		{"/api/v1/projects", http.StatusNotFound},
		{"/api/v1/projects/k3s-homelab", http.StatusNotFound},
		{"/internal/api/v1/profile", http.StatusNotFound},
		{"/internal/api/v1/projects", http.StatusNotFound},
		{"/internal/api/docs", http.StatusNotFound},
	}

	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Errorf("GET %s: got %d, want %d (body: %s)", tc.path, rec.Code, tc.wantStatus, rec.Body.String())
			}
		})
	}
}

func TestInternalRouterEndpoints(t *testing.T) {
	r := api.NewInternalRouter(newTestConfig(t))

	cases := []struct {
		path       string
		wantStatus int
	}{
		{"/internal/api/v1/health", http.StatusOK},
		{"/internal/api/v1/profile", http.StatusOK},
		{"/internal/api/v1/experience", http.StatusOK},
		{"/internal/api/v1/education", http.StatusOK},
		{"/internal/api/v1/projects", http.StatusOK},
		{"/internal/api/v1/projects?tag=go", http.StatusOK},
		{"/internal/api/v1/projects?featured=true", http.StatusOK},
		{"/internal/api/v1/projects/k3s-homelab", http.StatusOK},
		{"/internal/api/v1/projects/does-not-exist", http.StatusNotFound},
		{"/internal/api/docs", http.StatusOK},
		{"/internal/api/openapi.json", http.StatusOK},
		// Static assets and public prefix are not served on the internal listener.
		{"/", http.StatusNotFound},
		{"/api/v1/projects", http.StatusNotFound},
	}

	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			req.Header.Set("Authorization", "Bearer "+testInternalToken)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Errorf("GET %s: got %d, want %d (body: %s)", tc.path, rec.Code, tc.wantStatus, rec.Body.String())
			}
		})
	}
}

func TestInternalRouterRequiresAuth(t *testing.T) {
	r := api.NewInternalRouter(newTestConfig(t))

	for _, path := range []string{"/internal/api/v1/projects", "/internal/api/docs", "/internal/api/v1/health"} {
		t.Run("missing_"+path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("GET %s without token: got %d, want 401", path, rec.Code)
			}
		})
		t.Run("wrong_"+path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set("Authorization", "Bearer wrong-token")
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("GET %s with wrong token: got %d, want 401", path, rec.Code)
			}
		})
	}

	// Empty token fails closed.
	cfg := newTestConfig(t)
	cfg.InternalAPIToken = ""
	unconfigured := api.NewInternalRouter(cfg)
	req := httptest.NewRequest(http.MethodGet, "/internal/api/v1/projects", nil)
	req.Header.Set("Authorization", "Bearer anything")
	rec := httptest.NewRecorder()
	unconfigured.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 when INTERNAL_API_TOKEN is empty, got %d", rec.Code)
	}
}

func TestInternalProjectFilteringAndOpenAPI(t *testing.T) {
	r := api.NewInternalRouter(newTestConfig(t))

	req := httptest.NewRequest(http.MethodGet, "/internal/api/v1/projects?tag=dynamodb", nil)
	req.Header.Set("Authorization", "Bearer "+testInternalToken)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET filtered projects: status %d", rec.Code)
	}
	var filtered []content.ProjectSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &filtered); err != nil {
		t.Fatalf("decode filtered projects: %v", err)
	}
	if len(filtered) != 1 || filtered[0].Slug != "webhooks-as-a-service" {
		t.Errorf("expected only webhooks-as-a-service for tag=dynamodb, got %+v", filtered)
	}

	req = httptest.NewRequest(http.MethodGet, "/internal/api/openapi.json", nil)
	req.Header.Set("Authorization", "Bearer "+testInternalToken)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET openapi.json: status %d", rec.Code)
	}
	var spec map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &spec); err != nil {
		t.Fatalf("decode openapi.json: %v", err)
	}
	if spec["openapi"] != "3.1.0" {
		t.Errorf("expected openapi 3.1.0, got %v", spec["openapi"])
	}
}
