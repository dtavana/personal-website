package homeassistant_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dtavana/personal-website/internal/homeassistant"
)

func TestParseEntityList(t *testing.T) {
	got := homeassistant.ParseEntityList(" climate.thermostat , Sensor.Temp, , climate.thermostat ,weather.home ")
	want := []string{"climate.thermostat", "sensor.temp", "weather.home"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("index %d: got %q, want %q", i, got[i], want[i])
		}
	}
	if empty := homeassistant.ParseEntityList("  , , "); empty != nil {
		t.Errorf("expected nil for empty list, got %v", empty)
	}
}

func TestNewClientValidation(t *testing.T) {
	if _, err := homeassistant.NewClient(homeassistant.Config{Token: "tok"}); !errors.Is(err, homeassistant.ErrNotConfigured) {
		t.Errorf("expected ErrNotConfigured when BaseURL missing, got %v", err)
	}
	if _, err := homeassistant.NewClient(homeassistant.Config{BaseURL: "http://ha.local:8123"}); !errors.Is(err, homeassistant.ErrNotConfigured) {
		t.Errorf("expected ErrNotConfigured when Token missing, got %v", err)
	}
	if _, err := homeassistant.NewClient(homeassistant.Config{BaseURL: "ftp://ha.local", Token: "tok"}); err == nil {
		t.Error("expected error for non-http scheme")
	}
	if _, err := homeassistant.NewClient(homeassistant.Config{BaseURL: "http://ha.local:8123", Token: "tok", LowBatteryThreshold: 150}); err == nil {
		t.Error("expected error for threshold > 100")
	}
	var nilClient *homeassistant.Client
	if _, err := nilClient.GetSummary(context.Background()); !errors.Is(err, homeassistant.ErrNotConfigured) {
		t.Errorf("expected ErrNotConfigured on nil client, got %v", err)
	}
}

func TestGetSummaryAllowlistAndLowBattery(t *testing.T) {
	const secretToken = "super-secret-ha-token"
	var sawMethod, sawPath, sawAuth string

	ts := time.Date(2026, 12, 25, 18, 30, 0, 0, time.UTC)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawMethod = r.Method
		sawPath = r.URL.Path
		sawAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
			{
				"entity_id": "climate.thermostat",
				"state": "heat",
				"attributes": {
					"friendly_name": "Living Room Thermostat",
					"unit_of_measurement": "°F",
					"temperature": 70,
					"access_token": "should-never-leak"
				},
				"last_updated": "2026-12-25T18:20:00Z"
			},
			{
				"entity_id": "person.darius",
				"state": "home",
				"attributes": {
					"friendly_name": "Darius",
					"latitude": 42.3601,
					"longitude": -71.0589
				},
				"last_updated": "2026-12-25T18:25:00Z"
			},
			{
				"entity_id": "sensor.secret_camera_ip",
				"state": "10.10.10.99",
				"attributes": {
					"friendly_name": "Private Camera IP",
					"entity_picture": "/api/camera_proxy/camera.secret?token=abc"
				},
				"last_updated": "2026-12-25T18:25:00Z"
			},
			{
				"entity_id": "sensor.front_door_lock_battery",
				"state": "12",
				"attributes": {
					"friendly_name": "Front Door Lock Battery",
					"unit_of_measurement": "%",
					"device_class": "battery"
				},
				"last_updated": "2026-12-25T18:10:00Z"
			},
			{
				"entity_id": "sensor.window_sensor_battery",
				"state": "20",
				"attributes": {
					"friendly_name": "Window Sensor Battery",
					"unit_of_measurement": "%",
					"device_class": "battery"
				},
				"last_updated": "2026-12-25T18:12:00Z"
			},
			{
				"entity_id": "sensor.kitchen_battery",
				"state": "85",
				"attributes": {
					"friendly_name": "Kitchen Battery",
					"unit_of_measurement": "%",
					"device_class": "battery"
				},
				"last_updated": "2026-12-25T18:12:00Z"
			},
			{
				"entity_id": "sensor.offline_battery",
				"state": "unavailable",
				"attributes": {
					"friendly_name": "Offline Battery",
					"unit_of_measurement": "%",
					"device_class": "battery"
				},
				"last_updated": "2026-12-25T18:12:00Z"
			},
			{
				"entity_id": "sensor.voltage_battery",
				"state": "3.1",
				"attributes": {
					"friendly_name": "Voltage Battery",
					"unit_of_measurement": "V",
					"device_class": "battery"
				},
				"last_updated": "2026-12-25T18:12:00Z"
			}
		]`))
	}))
	defer srv.Close()

	client, err := homeassistant.NewClient(homeassistant.Config{
		BaseURL:             srv.URL,
		Token:               secretToken,
		Entities:            []string{"person.darius", "climate.thermostat"},
		LowBatteryThreshold: 20,
		CacheTTL:            30 * time.Second,
		Now:                 func() time.Time { return ts },
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	summary, err := client.GetSummary(context.Background())
	if err != nil {
		t.Fatalf("GetSummary: %v", err)
	}

	if sawMethod != http.MethodGet {
		t.Errorf("expected GET, got %s", sawMethod)
	}
	if sawPath != "/api/states" {
		t.Errorf("expected /api/states, got %s", sawPath)
	}
	if sawAuth != "Bearer "+secretToken {
		t.Errorf("unexpected Authorization header")
	}

	if summary.Cached {
		t.Error("expected first fetch to have cached=false")
	}
	if len(summary.Entities) != 2 {
		t.Fatalf("expected 2 allowlisted entities, got %d: %+v", len(summary.Entities), summary.Entities)
	}
	if summary.Entities[0].EntityID != "climate.thermostat" || summary.Entities[1].EntityID != "person.darius" {
		t.Errorf("expected sorted entities [climate.thermostat, person.darius], got %+v", summary.Entities)
	}

	if len(summary.LowBattery) != 2 {
		t.Fatalf("expected 2 low battery devices (12%% and 20%%), got %d: %+v", len(summary.LowBattery), summary.LowBattery)
	}
	if summary.LowBattery[0].EntityID != "sensor.front_door_lock_battery" || summary.LowBattery[0].Level != 12 {
		t.Errorf("unexpected first low battery device: %+v", summary.LowBattery[0])
	}
	if summary.LowBattery[1].EntityID != "sensor.window_sensor_battery" || summary.LowBattery[1].Level != 20 {
		t.Errorf("unexpected second low battery device: %+v", summary.LowBattery[1])
	}

	rawJSON, err := json.Marshal(summary)
	if err != nil {
		t.Fatalf("marshal summary: %v", err)
	}
	encoded := string(rawJSON)
	for _, forbidden := range []string{
		"sensor.secret_camera_ip",
		"10.10.10.99",
		"should-never-leak",
		"42.3601",
		"-71.0589",
		"entity_picture",
		"sensor.kitchen_battery",
		"sensor.voltage_battery",
		secretToken,
	} {
		if strings.Contains(encoded, forbidden) {
			t.Errorf("summary JSON leaked forbidden value %q: %s", forbidden, encoded)
		}
	}
}

func TestGetSummaryCachingAndConcurrency(t *testing.T) {
	var hits atomic.Int32
	nowMu := sync.Mutex{}
	currentTime := time.Date(2026, 12, 25, 18, 30, 0, 0, time.UTC)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"entity_id":"weather.home","state":"clear-night","attributes":{"friendly_name":"Home"},"last_updated":"2026-12-25T18:30:00Z"}]`))
	}))
	defer srv.Close()

	client, err := homeassistant.NewClient(homeassistant.Config{
		BaseURL:  srv.URL,
		Token:    "tok",
		Entities: []string{"weather.home"},
		CacheTTL: 30 * time.Second,
		Now: func() time.Time {
			nowMu.Lock()
			defer nowMu.Unlock()
			return currentTime
		},
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	// Concurrent cold requests should coalesce into a single upstream fetch.
	var wg sync.WaitGroup
	errs := make(chan error, 10)
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s, callErr := client.GetSummary(context.Background())
			if callErr != nil {
				errs <- callErr
				return
			}
			// Mutate returned slice to confirm cache returns defensive copies.
			if len(s.Entities) > 0 {
				s.Entities[0].State = "mutated"
			}
		}()
	}
	wg.Wait()
	close(errs)
	for callErr := range errs {
		t.Fatalf("concurrent GetSummary failed: %v", callErr)
	}
	if got := hits.Load(); got != 1 {
		t.Errorf("expected 1 upstream call for concurrent cold requests, got %d", got)
	}

	// Cached hit within TTL.
	cached, err := client.GetSummary(context.Background())
	if err != nil {
		t.Fatalf("cached GetSummary: %v", err)
	}
	if !cached.Cached {
		t.Error("expected cached=true on second call within TTL")
	}
	if cached.Entities[0].State != "clear-night" {
		t.Errorf("cache state was mutated: got %q", cached.Entities[0].State)
	}

	// Advance past TTL and verify refresh.
	nowMu.Lock()
	currentTime = currentTime.Add(31 * time.Second)
	nowMu.Unlock()

	refreshed, err := client.GetSummary(context.Background())
	if err != nil {
		t.Fatalf("refreshed GetSummary: %v", err)
	}
	if refreshed.Cached {
		t.Error("expected cached=false after TTL expiry")
	}
	if got := hits.Load(); got != 2 {
		t.Errorf("expected 2 upstream calls after TTL expiry, got %d", got)
	}
}

func TestGetSummaryUpstreamErrorsAndNoTokenLeak(t *testing.T) {
	const secretToken = "top-secret-bearer-token-xyz"

	cases := []struct {
		name      string
		status    int
		body      string
		wantErrIs error
	}{
		{"unauthorized", http.StatusUnauthorized, `{"message":"invalid token"}`, homeassistant.ErrUnauthorized},
		{"forbidden", http.StatusForbidden, `{"message":"forbidden"}`, homeassistant.ErrUnauthorized},
		{"server_error", http.StatusInternalServerError, `boom`, homeassistant.ErrUpstream},
		{"bad_json", http.StatusOK, `{not-json`, homeassistant.ErrUpstream},
		{"redirect_blocked", http.StatusFound, ``, homeassistant.ErrUpstream},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if tc.status == http.StatusFound {
					w.Header().Set("Location", "http://evil.example/steal")
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			client, err := homeassistant.NewClient(homeassistant.Config{
				BaseURL: srv.URL,
				Token:   secretToken,
			})
			if err != nil {
				t.Fatalf("NewClient: %v", err)
			}

			_, err = client.GetSummary(context.Background())
			if !errors.Is(err, tc.wantErrIs) {
				t.Fatalf("got error %v, want %v", err, tc.wantErrIs)
			}
			if strings.Contains(err.Error(), secretToken) {
				t.Errorf("error leaked token: %v", err)
			}
		})
	}
}

func TestGetSummaryEmptyAllowlistNeverLeaksArbitraryEntities(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[
			{"entity_id":"switch.bedroom","state":"on","attributes":{"friendly_name":"Bedroom"},"last_updated":"2026-12-25T18:00:00Z"},
			{"entity_id":"sensor.door_battery","state":"15","attributes":{"friendly_name":"Door Battery","unit_of_measurement":"%","device_class":"battery"},"last_updated":"2026-12-25T18:00:00Z"}
		]`))
	}))
	defer srv.Close()

	client, err := homeassistant.NewClient(homeassistant.Config{
		BaseURL: srv.URL,
		Token:   "tok",
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	summary, err := client.GetSummary(context.Background())
	if err != nil {
		t.Fatalf("GetSummary: %v", err)
	}
	if len(summary.Entities) != 0 {
		t.Errorf("expected 0 entities with empty allowlist, got %+v", summary.Entities)
	}
	if len(summary.LowBattery) != 1 || summary.LowBattery[0].EntityID != "sensor.door_battery" {
		t.Errorf("expected door battery alert, got %+v", summary.LowBattery)
	}
}
