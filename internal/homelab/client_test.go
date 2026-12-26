package homelab

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type mockSample struct {
	metric map[string]string
	value  string
}

func writePromVector(w http.ResponseWriter, samples []mockSample) {
	type outSample struct {
		Metric map[string]string `json:"metric"`
		Value  []any             `json:"value"`
	}
	res := make([]outSample, 0, len(samples))
	for _, s := range samples {
		res = append(res, outSample{
			Metric: s.metric,
			Value:  []any{1700000000.0, s.value},
		})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status": "success",
		"data": map[string]any{
			"resultType": "vector",
			"result":     res,
		},
	})
}

func healthyPromFixtures() map[string][]mockSample {
	return map[string][]mockSample{
		queryNodeReady: {
			{metric: map[string]string{"node": "k3s-1", "status": "true"}, value: "1"},
			{metric: map[string]string{"node": "k3s-2", "status": "true"}, value: "1"},
			{metric: map[string]string{"node": "k3s-3", "status": "true"}, value: "1"},
			{metric: map[string]string{"node": "k3s-3", "status": "false"}, value: "0"},
		},
		queryNodeCPU: {
			{metric: map[string]string{"instance": "k3s-1:9100"}, value: "10.0"},
			{metric: map[string]string{"instance": "k3s-2:9100"}, value: "20.0"},
			{metric: map[string]string{"instance": "k3s-3:9100"}, value: "30.0"},
		},
		queryNodeMemory: {
			{metric: map[string]string{"instance": "k3s-1:9100"}, value: "40.0"},
			{metric: map[string]string{"instance": "k3s-2:9100"}, value: "50.0"},
			{metric: map[string]string{"instance": "k3s-3:9100"}, value: "60.0"},
		},
		queryNodeTemps: {
			{metric: map[string]string{"instance": "k3s-2:9100"}, value: "52.34"},
			{metric: map[string]string{"instance": "k3s-1:9100"}, value: "47.86"},
		},
		queryLonghornRobust: {
			{metric: map[string]string{"volume": "vol-a", "state": "healthy"}, value: "1"},
			{metric: map[string]string{"volume": "vol-a", "state": "degraded"}, value: "0"},
			{metric: map[string]string{"volume": "vol-b", "state": "healthy"}, value: "1"},
		},
		queryLonghornCap: {
			{metric: map[string]string{}, value: "1000000000"},
		},
		queryLonghornUsed: {
			{metric: map[string]string{}, value: "250000000"},
		},
		queryFluxReady: {
			{metric: map[string]string{"kind": "Kustomization", "namespace": "flux-system", "name": "infrastructure", "status": "True"}, value: "1"},
			{metric: map[string]string{"kind": "Kustomization", "namespace": "flux-system", "name": "apps", "status": "True"}, value: "1"},
			{metric: map[string]string{"kind": "HelmRelease", "namespace": "flux-system", "name": "longhorn", "status": "True"}, value: "1"},
		},
		queryCNPGCollectorUp: {
			{metric: map[string]string{"namespace": "postgres-system", "cluster": "homelab-postgres", "pod": "homelab-postgres-1"}, value: "1"},
		},
		queryFiringAlerts: {
			// Watchdog should be ignored.
			{metric: map[string]string{"alertname": "Watchdog", "severity": "none"}, value: "1"},
		},
	}
}

func newMockPromServer(t *testing.T, handler func(w http.ResponseWriter, query string)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/query" {
			http.NotFound(w, r)
			return
		}
		handler(w, r.URL.Query().Get("query"))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestNewClientValidation(t *testing.T) {
	if _, err := NewClient(Config{}); err == nil {
		t.Fatal("expected error for empty base URL")
	}
	if _, err := NewClient(Config{BaseURL: "ftp://prom:9090"}); err == nil {
		t.Fatal("expected error for non-http scheme")
	}
	if _, err := NewClient(Config{BaseURL: "http://"}); err == nil {
		t.Fatal("expected error for missing host")
	}
	c, err := NewClient(Config{BaseURL: "https://user:secret@prom.internal:9090/?token=abc#frag"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if strings.Contains(c.baseURL, "secret") || strings.Contains(c.baseURL, "token=abc") || strings.Contains(c.baseURL, "frag") {
		t.Fatalf("expected credentials/query/fragment stripped, got %q", c.baseURL)
	}
	if c.baseURL != "https://prom.internal:9090" {
		t.Fatalf("unexpected normalized URL: %q", c.baseURL)
	}
}

func TestSummaryHappyPath(t *testing.T) {
	fixtures := healthyPromFixtures()
	srv := newMockPromServer(t, func(w http.ResponseWriter, query string) {
		writePromVector(w, fixtures[query])
	})

	client, err := NewClient(Config{BaseURL: srv.URL, CacheTTL: 30 * time.Second})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	got, err := client.Summary(context.Background())
	if err != nil {
		t.Fatalf("Summary: %v", err)
	}

	if got.Status != StatusOK {
		t.Errorf("status: got %q, want %q", got.Status, StatusOK)
	}
	if got.Cached {
		t.Errorf("expected cached=false on initial fetch")
	}
	if len(got.DegradedSections) != 0 {
		t.Errorf("unexpected degraded sections: %v", got.DegradedSections)
	}
	if got.Cluster == nil {
		t.Fatal("expected cluster summary")
	}
	if got.Cluster.NodeCount != 3 || got.Cluster.ReadyCount != 3 {
		t.Errorf("nodes: got %d/%d, want 3/3", got.Cluster.ReadyCount, got.Cluster.NodeCount)
	}
	if got.Cluster.CPUUtilizationPercent == nil || *got.Cluster.CPUUtilizationPercent != 20.0 {
		t.Errorf("cpu: got %v, want 20.0", got.Cluster.CPUUtilizationPercent)
	}
	if got.Cluster.MemoryUtilizationPercent == nil || *got.Cluster.MemoryUtilizationPercent != 50.0 {
		t.Errorf("memory: got %v, want 50.0", got.Cluster.MemoryUtilizationPercent)
	}
	if len(got.Cluster.NodeTemperaturesCelsius) != 2 || got.Cluster.NodeTemperaturesCelsius[0].Node != "k3s-1:9100" || got.Cluster.NodeTemperaturesCelsius[0].Celsius != 47.9 {
		t.Errorf("temps: got %+v", got.Cluster.NodeTemperaturesCelsius)
	}

	if got.Storage == nil {
		t.Fatal("expected storage summary")
	}
	if got.Storage.VolumeCount != 2 || got.Storage.HealthyVolumes != 2 {
		t.Errorf("storage volumes: got %+v", got.Storage)
	}
	if got.Storage.UtilizationPercent == nil || *got.Storage.UtilizationPercent != 25.0 {
		t.Errorf("storage util: got %v, want 25.0", got.Storage.UtilizationPercent)
	}

	if got.GitOps == nil {
		t.Fatal("expected gitops summary")
	}
	if got.GitOps.Kustomizations.Total != 2 || got.GitOps.Kustomizations.Ready != 2 {
		t.Errorf("kustomizations: got %+v", got.GitOps.Kustomizations)
	}
	if got.GitOps.HelmReleases.Total != 1 || got.GitOps.HelmReleases.Ready != 1 {
		t.Errorf("helm releases: got %+v", got.GitOps.HelmReleases)
	}

	if got.Database == nil || len(got.Database.Clusters) != 1 {
		t.Fatalf("database: got %+v", got.Database)
	}
	db := got.Database.Clusters[0]
	if db.Name != "homelab-postgres" || db.Namespace != "postgres-system" || !db.Ready || db.ReadyInstances != 1 {
		t.Errorf("unexpected db cluster: %+v", db)
	}

	if got.Alerts.FiringCount != 0 || len(got.Alerts.Alerts) != 0 {
		t.Errorf("expected Watchdog excluded and 0 alerts, got %+v", got.Alerts)
	}
}

func TestSummaryPartialMissingOptionalMetrics(t *testing.T) {
	srv := newMockPromServer(t, func(w http.ResponseWriter, query string) {
		switch query {
		case queryNodeReady:
			writePromVector(w, []mockSample{
				{metric: map[string]string{"node": "k3s-1", "status": "true"}, value: "1"},
			})
		default:
			writePromVector(w, nil)
		}
	})

	client, err := NewClient(Config{BaseURL: srv.URL})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	got, err := client.Summary(context.Background())
	if err != nil {
		t.Fatalf("Summary: %v", err)
	}
	if got.Status != StatusOK {
		t.Errorf("status: got %q, want %q", got.Status, StatusOK)
	}
	if got.Storage != nil || got.GitOps != nil || got.Database != nil {
		t.Errorf("expected absent optional sections to be nil, got storage=%v gitops=%v db=%v", got.Storage, got.GitOps, got.Database)
	}
	if len(got.Cluster.NodeTemperaturesCelsius) != 0 {
		t.Errorf("expected no temps, got %+v", got.Cluster.NodeTemperaturesCelsius)
	}
}

func TestSummaryMissingClusterMetricsDegrades(t *testing.T) {
	srv := newMockPromServer(t, func(w http.ResponseWriter, _ string) {
		writePromVector(w, nil)
	})
	client, err := NewClient(Config{BaseURL: srv.URL})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	got, err := client.Summary(context.Background())
	if err != nil {
		t.Fatalf("Summary: %v", err)
	}
	if got.Status != StatusDegraded {
		t.Errorf("status: got %q, want %q", got.Status, StatusDegraded)
	}
	if len(got.DegradedSections) != 1 || got.DegradedSections[0] != "cluster" {
		t.Errorf("degraded_sections: got %v, want [cluster]", got.DegradedSections)
	}
}

func TestSummaryStatusEscalationAndAlerts(t *testing.T) {
	t.Run("warning_alert_and_failed_flux_degraded", func(t *testing.T) {
		fixtures := healthyPromFixtures()
		fixtures[queryFluxReady] = []mockSample{
			{metric: map[string]string{"kind": "HelmRelease", "namespace": "flux-system", "name": "pihole", "status": "False"}, value: "1"},
			{metric: map[string]string{"kind": "HelmRelease", "namespace": "flux-system", "name": "pihole", "status": "True"}, value: "1"},
		}
		fixtures[queryFiringAlerts] = []mockSample{
			{metric: map[string]string{"alertname": "Watchdog", "severity": "none"}, value: "1"},
			{metric: map[string]string{"alertname": "HighCPU", "severity": "warning", "namespace": "apps"}, value: "1"},
			{metric: map[string]string{"alertname": "HighCPU", "severity": "warning", "namespace": "apps"}, value: "1"},
		}
		srv := newMockPromServer(t, func(w http.ResponseWriter, query string) {
			writePromVector(w, fixtures[query])
		})
		client, _ := NewClient(Config{BaseURL: srv.URL})
		got, err := client.Summary(context.Background())
		if err != nil {
			t.Fatalf("Summary: %v", err)
		}
		if got.Status != StatusDegraded {
			t.Errorf("status: got %q, want %q", got.Status, StatusDegraded)
		}
		if got.GitOps.HelmReleases.Failed != 1 || got.GitOps.HelmReleases.Total != 1 {
			t.Errorf("expected worst status False to win, got %+v", got.GitOps.HelmReleases)
		}
		if got.Alerts.FiringCount != 1 {
			t.Errorf("expected deduped firing_count=1, got %d", got.Alerts.FiringCount)
		}
	})

	t.Run("critical_alert_error", func(t *testing.T) {
		fixtures := healthyPromFixtures()
		fixtures[queryFiringAlerts] = []mockSample{
			{metric: map[string]string{"alertname": "DiskWarn", "severity": "warning", "namespace": "longhorn-system"}, value: "1"},
			{metric: map[string]string{"alertname": "NodeDown", "severity": "critical", "namespace": "kube-system"}, value: "1"},
		}
		srv := newMockPromServer(t, func(w http.ResponseWriter, query string) {
			writePromVector(w, fixtures[query])
		})
		client, _ := NewClient(Config{BaseURL: srv.URL})
		got, err := client.Summary(context.Background())
		if err != nil {
			t.Fatalf("Summary: %v", err)
		}
		if got.Status != StatusError {
			t.Errorf("status: got %q, want %q", got.Status, StatusError)
		}
		if got.Alerts.FiringCount != 2 || got.Alerts.Alerts[0].AlertName != "NodeDown" {
			t.Errorf("expected critical alert sorted first, got %+v", got.Alerts)
		}
	})

	t.Run("faulted_volume_error", func(t *testing.T) {
		fixtures := healthyPromFixtures()
		fixtures[queryLonghornRobust] = []mockSample{
			{metric: map[string]string{"volume": "vol-bad", "state": "faulted"}, value: "1"},
		}
		srv := newMockPromServer(t, func(w http.ResponseWriter, query string) {
			writePromVector(w, fixtures[query])
		})
		client, _ := NewClient(Config{BaseURL: srv.URL})
		got, err := client.Summary(context.Background())
		if err != nil {
			t.Fatalf("Summary: %v", err)
		}
		if got.Status != StatusError {
			t.Errorf("status: got %q, want %q", got.Status, StatusError)
		}
		if got.Storage.FaultedVolumes != 1 {
			t.Errorf("expected faulted_volumes=1, got %+v", got.Storage)
		}
	})

	t.Run("zero_ready_nodes_error", func(t *testing.T) {
		fixtures := healthyPromFixtures()
		fixtures[queryNodeReady] = []mockSample{
			{metric: map[string]string{"node": "k3s-1", "status": "false"}, value: "1"},
		}
		srv := newMockPromServer(t, func(w http.ResponseWriter, query string) {
			writePromVector(w, fixtures[query])
		})
		client, _ := NewClient(Config{BaseURL: srv.URL})
		got, err := client.Summary(context.Background())
		if err != nil {
			t.Fatalf("Summary: %v", err)
		}
		if got.Status != StatusError {
			t.Errorf("status: got %q, want %q", got.Status, StatusError)
		}
	})

	t.Run("cnpg_down_degraded", func(t *testing.T) {
		fixtures := healthyPromFixtures()
		fixtures[queryCNPGCollectorUp] = []mockSample{
			{metric: map[string]string{"namespace": "postgres-system", "cluster": "homelab-postgres", "pod": "homelab-postgres-1"}, value: "0"},
		}
		srv := newMockPromServer(t, func(w http.ResponseWriter, query string) {
			writePromVector(w, fixtures[query])
		})
		client, _ := NewClient(Config{BaseURL: srv.URL})
		got, err := client.Summary(context.Background())
		if err != nil {
			t.Fatalf("Summary: %v", err)
		}
		if got.Status != StatusDegraded {
			t.Errorf("status: got %q, want %q", got.Status, StatusDegraded)
		}
		if got.Database.Clusters[0].Ready {
			t.Errorf("expected db cluster not ready")
		}
	})
}

func TestSummaryCacheAndConcurrency(t *testing.T) {
	fixtures := healthyPromFixtures()
	var reqCount atomic.Int64
	srv := newMockPromServer(t, func(w http.ResponseWriter, query string) {
		reqCount.Add(1)
		writePromVector(w, fixtures[query])
	})

	current := time.Date(2026, 12, 25, 19, 0, 0, 0, time.UTC)
	var timeMu sync.Mutex

	client, err := NewClient(Config{BaseURL: srv.URL, CacheTTL: 30 * time.Second})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	client.now = func() time.Time {
		timeMu.Lock()
		defer timeMu.Unlock()
		return current
	}

	first, err := client.Summary(context.Background())
	if err != nil {
		t.Fatalf("first Summary: %v", err)
	}
	if first.Cached {
		t.Fatal("expected first call cached=false")
	}
	afterFirst := reqCount.Load()
	if afterFirst == 0 {
		t.Fatal("expected Prometheus queries on cache miss")
	}

	// Mutating returned summary must not corrupt cached copy.
	first.Alerts.Alerts = append(first.Alerts.Alerts, Alert{AlertName: "Mutated"})
	first.Cluster.NodeCount = 999

	// Concurrent reads within TTL must hit cache without extra requests.
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, callErr := client.Summary(context.Background())
			if callErr != nil {
				t.Errorf("cached Summary: %v", callErr)
				return
			}
			if !got.Cached {
				t.Errorf("expected cached=true")
			}
			if got.Cluster.NodeCount != 3 {
				t.Errorf("cache mutated: got node_count=%d, want 3", got.Cluster.NodeCount)
			}
			if len(got.Alerts.Alerts) != 0 {
				t.Errorf("cache alerts mutated: %+v", got.Alerts.Alerts)
			}
		}()
	}
	wg.Wait()

	if reqCount.Load() != afterFirst {
		t.Errorf("expected no extra upstream requests during cache TTL: got %d, want %d", reqCount.Load(), afterFirst)
	}

	// Advance past TTL -> fresh fetch.
	timeMu.Lock()
	current = current.Add(31 * time.Second)
	timeMu.Unlock()

	refreshed, err := client.Summary(context.Background())
	if err != nil {
		t.Fatalf("refreshed Summary: %v", err)
	}
	if refreshed.Cached {
		t.Error("expected cached=false after TTL expiry")
	}
	if reqCount.Load() <= afterFirst {
		t.Error("expected upstream requests after TTL expiry")
	}
}

func TestSummaryUpstreamErrors(t *testing.T) {
	t.Run("all_queries_500_returns_error", func(t *testing.T) {
		srv := newMockPromServer(t, func(w http.ResponseWriter, _ string) {
			http.Error(w, "internal secret error", http.StatusInternalServerError)
		})
		client, _ := NewClient(Config{BaseURL: srv.URL})
		_, err := client.Summary(context.Background())
		if err == nil {
			t.Fatal("expected error when all Prometheus queries fail")
		}
		if strings.Contains(err.Error(), "secret") {
			t.Fatalf("upstream body leaked in error: %v", err)
		}
	})

	t.Run("partial_query_failure_degrades_and_skips_cache", func(t *testing.T) {
		fixtures := healthyPromFixtures()
		var reqCount atomic.Int64
		srv := newMockPromServer(t, func(w http.ResponseWriter, query string) {
			reqCount.Add(1)
			if query == queryLonghornRobust {
				http.Error(w, "boom", http.StatusBadGateway)
				return
			}
			writePromVector(w, fixtures[query])
		})
		client, _ := NewClient(Config{BaseURL: srv.URL, CacheTTL: 30 * time.Second})
		got, err := client.Summary(context.Background())
		if err != nil {
			t.Fatalf("expected graceful degradation, got error: %v", err)
		}
		if got.Status != StatusDegraded {
			t.Errorf("status: got %q, want %q", got.Status, StatusDegraded)
		}
		if len(got.DegradedSections) != 1 || got.DegradedSections[0] != "storage" {
			t.Errorf("degraded_sections: got %v, want [storage]", got.DegradedSections)
		}

		// Second call should NOT be cached because the first had a degraded section.
		beforeSecond := reqCount.Load()
		second, err := client.Summary(context.Background())
		if err != nil {
			t.Fatalf("second Summary: %v", err)
		}
		if second.Cached {
			t.Error("expected partial-failure response not to be cached")
		}
		if reqCount.Load() <= beforeSecond {
			t.Error("expected retry against Prometheus after partial failure")
		}
	})

	t.Run("non_success_status_and_timeout", func(t *testing.T) {
		srv := newMockPromServer(t, func(w http.ResponseWriter, _ string) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"error","error":"bad_data"}`))
		})
		client, _ := NewClient(Config{BaseURL: srv.URL})
		if _, err := client.Summary(context.Background()); err == nil {
			t.Fatal("expected error for non-success Prometheus status")
		}

		slow := newMockPromServer(t, func(w http.ResponseWriter, _ string) {
			time.Sleep(150 * time.Millisecond)
			writePromVector(w, nil)
		})
		timeoutClient, _ := NewClient(Config{BaseURL: slow.URL, QueryTimeout: 30 * time.Millisecond})
		if _, err := timeoutClient.Summary(context.Background()); err == nil {
			t.Fatal("expected timeout error from slow Prometheus")
		}
	})
}
