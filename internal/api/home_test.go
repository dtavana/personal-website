package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dtavana/personal-website/internal/api"
	"github.com/dtavana/personal-website/internal/homeassistant"
)

func TestHomeSummaryNotOnPublicRouter(t *testing.T) {
	cfg := newTestConfig(t)
	r := api.NewPublicRouter(cfg)

	for _, path := range []string{"/api/v1/home/summary", "/internal/api/v1/home/summary"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s on public router: got %d, want 404", path, rec.Code)
		}
	}
}

func TestHomeSummaryRequiresInternalBearerAuth(t *testing.T) {
	cfg := newTestConfig(t)
	r := api.NewInternalRouter(cfg)

	req := httptest.NewRequest(http.MethodGet, "/internal/api/v1/home/summary", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("GET without bearer token: got %d, want 401", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/internal/api/v1/home/summary", nil)
	req.Header.Set("Authorization", "Bearer wrong")
	rec = httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("GET with wrong bearer token: got %d, want 401", rec.Code)
	}
}

func TestHomeSummaryUnconfiguredReturns503(t *testing.T) {
	cfg := newTestConfig(t)
	cfg.HomeAssistant = nil
	r := api.NewInternalRouter(cfg)

	req := httptest.NewRequest(http.MethodGet, "/internal/api/v1/home/summary", nil)
	req.Header.Set("Authorization", "Bearer "+testInternalToken)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("got %d, want 503 (body: %s)", rec.Code, rec.Body.String())
	}
}

func TestHomeSummaryHappyPathAndFiltering(t *testing.T) {
	const haToken = "ha-secret-token"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/states" {
			t.Errorf("unexpected HA request: %s %s", r.Method, r.URL.Path)
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+haToken {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
			{"entity_id":"climate.thermostat","state":"heat","attributes":{"friendly_name":"Thermostat","unit_of_measurement":"°F"},"last_updated":"2026-12-25T18:30:00Z"},
			{"entity_id":"sensor.private_device","state":"secret","attributes":{"friendly_name":"Private"},"last_updated":"2026-12-25T18:30:00Z"},
			{"entity_id":"sensor.lock_battery","state":"14","attributes":{"friendly_name":"Lock Battery","unit_of_measurement":"%","device_class":"battery"},"last_updated":"2026-12-25T18:20:00Z"}
		]`))
	}))
	defer srv.Close()

	haClient, err := homeassistant.NewClient(homeassistant.Config{
		BaseURL:             srv.URL,
		Token:               haToken,
		Entities:            []string{"climate.thermostat"},
		LowBatteryThreshold: 20,
		CacheTTL:            30 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	cfg := newTestConfig(t)
	cfg.HomeAssistant = haClient
	r := api.NewInternalRouter(cfg)

	req := httptest.NewRequest(http.MethodGet, "/internal/api/v1/home/summary", nil)
	req.Header.Set("Authorization", "Bearer "+testInternalToken)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}

	body := rec.Body.String()
	if strings.Contains(body, "sensor.private_device") || strings.Contains(body, haToken) {
		t.Fatalf("response leaked non-allowlisted entity or token: %s", body)
	}

	var summary homeassistant.Summary
	if err := json.Unmarshal(rec.Body.Bytes(), &summary); err != nil {
		t.Fatalf("decode summary: %v", err)
	}
	if len(summary.Entities) != 1 || summary.Entities[0].EntityID != "climate.thermostat" {
		t.Errorf("unexpected entities: %+v", summary.Entities)
	}
	if len(summary.LowBattery) != 1 || summary.LowBattery[0].EntityID != "sensor.lock_battery" {
		t.Errorf("unexpected low_battery: %+v", summary.LowBattery)
	}
	if summary.Cached {
		t.Error("expected first response to have cached=false")
	}

	// Second call hits cache.
	req2 := httptest.NewRequest(http.MethodGet, "/internal/api/v1/home/summary", nil)
	req2.Header.Set("Authorization", "Bearer "+testInternalToken)
	rec2 := httptest.NewRecorder()
	r.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("second call got %d, want 200", rec2.Code)
	}
	var cached homeassistant.Summary
	if err := json.Unmarshal(rec2.Body.Bytes(), &cached); err != nil {
		t.Fatalf("decode cached summary: %v", err)
	}
	if !cached.Cached {
		t.Error("expected second response to have cached=true")
	}
}

func TestHomeSummaryUpstreamErrors(t *testing.T) {
	const haToken = "ha-secret-token"

	for _, status := range []int{http.StatusUnauthorized, http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(status)
			}))
			defer srv.Close()

			haClient, err := homeassistant.NewClient(homeassistant.Config{
				BaseURL: srv.URL,
				Token:   haToken,
			})
			if err != nil {
				t.Fatalf("NewClient: %v", err)
			}

			cfg := newTestConfig(t)
			cfg.HomeAssistant = haClient
			r := api.NewInternalRouter(cfg)

			req := httptest.NewRequest(http.MethodGet, "/internal/api/v1/home/summary", nil)
			req.Header.Set("Authorization", "Bearer "+testInternalToken)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadGateway {
				t.Errorf("upstream %d: got %d, want 502 (body: %s)", status, rec.Code, rec.Body.String())
			}
			if strings.Contains(rec.Body.String(), haToken) {
				t.Errorf("error response leaked HA token: %s", rec.Body.String())
			}
		})
	}
}
