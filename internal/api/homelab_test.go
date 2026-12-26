package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dtavana/personal-website/internal/api"
	"github.com/dtavana/personal-website/internal/homelab"
)

func TestHomelabRouteNotOnPublicRouter(t *testing.T) {
	r := api.NewPublicRouter(newTestConfig(t))

	for _, path := range []string{"/api/v1/homelab/summary", "/internal/api/v1/homelab/summary"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s on public router: got %d, want 404", path, rec.Code)
		}
	}
}

func TestHomelabRouteRequiresBearerAuth(t *testing.T) {
	r := api.NewInternalRouter(newTestConfig(t))

	req := httptest.NewRequest(http.MethodGet, "/internal/api/v1/homelab/summary", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("missing token: got %d, want 401", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/internal/api/v1/homelab/summary", nil)
	req.Header.Set("Authorization", "Bearer wrong-token")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("wrong token: got %d, want 401", rec.Code)
	}

	emptyCfg := newTestConfig(t)
	emptyCfg.InternalAPIToken = ""
	unconfiguredAuth := api.NewInternalRouter(emptyCfg)
	req = httptest.NewRequest(http.MethodGet, "/internal/api/v1/homelab/summary", nil)
	req.Header.Set("Authorization", "Bearer anything")
	rec = httptest.NewRecorder()
	unconfiguredAuth.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("empty INTERNAL_API_TOKEN: got %d, want 401", rec.Code)
	}
}

func TestHomelabRouteUnconfiguredReturns503(t *testing.T) {
	cfg := newTestConfig(t)
	cfg.Homelab = nil
	r := api.NewInternalRouter(cfg)

	req := httptest.NewRequest(http.MethodGet, "/internal/api/v1/homelab/summary", nil)
	req.Header.Set("Authorization", "Bearer "+testInternalToken)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("got %d, want 503 (body: %s)", rec.Code, rec.Body.String())
	}
}

func TestHomelabRouteHappyPathAndCaching(t *testing.T) {
	prom := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/query" {
			http.NotFound(w, r)
			return
		}
		q := r.URL.Query().Get("query")
		var result []map[string]any
		switch {
		case strings.Contains(q, "kube_node_status_condition"):
			result = []map[string]any{
				{"metric": map[string]string{"node": "k3s-1", "status": "true"}, "value": []any{1700000000, "1"}},
				{"metric": map[string]string{"node": "k3s-2", "status": "true"}, "value": []any{1700000000, "1"}},
			}
		case strings.Contains(q, "gotk_reconcile_condition"):
			result = []map[string]any{
				{"metric": map[string]string{"kind": "Kustomization", "namespace": "flux-system", "name": "apps", "status": "True"}, "value": []any{1700000000, "1"}},
			}
		case strings.Contains(q, "cnpg_collector_up"):
			result = []map[string]any{
				{"metric": map[string]string{"namespace": "postgres-system", "cluster": "homelab-postgres", "pod": "homelab-postgres-1"}, "value": []any{1700000000, "1"}},
			}
		default:
			result = []map[string]any{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status": "success",
			"data":   map[string]any{"resultType": "vector", "result": result},
		})
	}))
	defer prom.Close()

	hl, err := homelab.NewClient(homelab.Config{
		BaseURL:  prom.URL,
		CacheTTL: 30 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	cfg := newTestConfig(t)
	cfg.Homelab = hl
	r := api.NewInternalRouter(cfg)

	// First call: fresh.
	req := httptest.NewRequest(http.MethodGet, "/internal/api/v1/homelab/summary", nil)
	req.Header.Set("Authorization", "Bearer "+testInternalToken)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("first GET: got %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}

	var first homelab.Summary
	if err := json.Unmarshal(rec.Body.Bytes(), &first); err != nil {
		t.Fatalf("decode first: %v", err)
	}
	if first.Status != homelab.StatusOK || first.Cached {
		t.Errorf("unexpected first summary: status=%q cached=%v", first.Status, first.Cached)
	}
	if first.Cluster == nil || first.Cluster.ReadyCount != 2 {
		t.Errorf("unexpected cluster: %+v", first.Cluster)
	}

	// Second call: cached.
	req = httptest.NewRequest(http.MethodGet, "/internal/api/v1/homelab/summary", nil)
	req.Header.Set("Authorization", "Bearer "+testInternalToken)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("second GET: got %d, want 200", rec.Code)
	}
	var second homelab.Summary
	if err := json.Unmarshal(rec.Body.Bytes(), &second); err != nil {
		t.Fatalf("decode second: %v", err)
	}
	if !second.Cached || !second.FetchedAt.Equal(first.FetchedAt) {
		t.Errorf("expected cached hit with matching fetched_at: first=%+v second=%+v", first.FetchedAt, second)
	}

	// Verify OpenAPI spec documents the route.
	req = httptest.NewRequest(http.MethodGet, "/internal/api/openapi.json", nil)
	req.Header.Set("Authorization", "Bearer "+testInternalToken)
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET openapi.json: got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"/internal/api/v1/homelab/summary"`) {
		t.Errorf("OpenAPI spec missing /internal/api/v1/homelab/summary")
	}
}

func TestHomelabRouteUpstreamErrorReturns502Sanitized(t *testing.T) {
	prom := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "internal-secret-token-leak", http.StatusInternalServerError)
	}))
	defer prom.Close()

	hl, err := homelab.NewClient(homelab.Config{BaseURL: prom.URL})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	cfg := newTestConfig(t)
	cfg.Homelab = hl
	r := api.NewInternalRouter(cfg)

	req := httptest.NewRequest(http.MethodGet, "/internal/api/v1/homelab/summary", nil)
	req.Header.Set("Authorization", "Bearer "+testInternalToken)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("got %d, want 502 (body: %s)", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "secret") || strings.Contains(rec.Body.String(), prom.URL) {
		t.Errorf("upstream details leaked in error response: %s", rec.Body.String())
	}
}
