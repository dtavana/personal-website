package pihole_test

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

	"github.com/dtavana/personal-website/internal/pihole"
)

type fakePihole struct {
	mu           sync.Mutex
	validSID     string
	password     string
	authCalls    atomic.Int32
	summaryCalls atomic.Int32
	blocking     string
	topDomains   []map[string]any
	forceStatus  int
}

func newFakePihole(t *testing.T, password string) (*fakePihole, *httptest.Server) {
	t.Helper()
	fp := &fakePihole{
		validSID: "sid-1",
		password: password,
		blocking: "enabled",
		topDomains: []map[string]any{
			{"domain": "ads1.example.com", "count": 500},
			{"domain": "ads2.example.com", "count": 300},
			{"domain": "ads3.example.com", "count": 200},
			{"domain": "ads4.example.com", "count": 100},
			{"domain": "ads5.example.com", "count": 50},
			{"domain": "ads6.example.com", "count": 25},
		},
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		if r.URL.Path == "/api/auth" && r.Method == http.MethodPost {
			fp.authCalls.Add(1)
			var req struct {
				Password string `json:"password"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if req.Password != fp.password {
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"session": map[string]any{"valid": false, "message": "password incorrect"},
				})
				return
			}
			fp.mu.Lock()
			sid := fp.validSID
			fp.mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{
				"session": map[string]any{
					"valid":    true,
					"totp":     false,
					"sid":      sid,
					"validity": 300,
				},
			})
			return
		}

		fp.mu.Lock()
		expectedSID := fp.validSID
		forceStatus := fp.forceStatus
		blocking := fp.blocking
		top := fp.topDomains
		fp.mu.Unlock()

		if fp.password != "" && r.Header.Get("X-FTL-SID") != expectedSID {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"key": "unauthorized"}})
			return
		}

		if forceStatus != 0 {
			w.WriteHeader(forceStatus)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": "forced"})
			return
		}

		switch r.URL.Path {
		case "/api/stats/summary":
			fp.summaryCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"queries": map[string]any{
					"total":           233512,
					"blocked":         23496,
					"percent_blocked": 10.06201,
				},
				"clients": map[string]any{
					"active": 24,
					"total":  31,
				},
				"gravity": map[string]any{
					"domains_being_blocked": 165606,
				},
			})
		case "/api/dns/blocking":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"blocking": blocking,
				"timer":    nil,
			})
		case "/api/stats/top_domains":
			if r.URL.Query().Get("blocked") != "true" {
				t.Errorf("expected blocked=true query param, got %q", r.URL.RawQuery)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"domains": top,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return fp, srv
}

func TestClientSummaryHappyPathAndCaching(t *testing.T) {
	fp, srv := newFakePihole(t, "secret-pass")

	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	clock := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}

	client, err := pihole.NewClient(pihole.Config{
		BaseURL:  srv.URL + "/",
		Password: "secret-pass",
		CacheTTL: 30 * time.Second,
		Now:      clock,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	s1, err := client.Summary(context.Background())
	if err != nil {
		t.Fatalf("first Summary: %v", err)
	}
	if s1.Cached {
		t.Errorf("expected first summary to have Cached=false")
	}
	if s1.Blocking != "enabled" || !s1.BlockingEnabled {
		t.Errorf("unexpected blocking status: %q / %v", s1.Blocking, s1.BlockingEnabled)
	}
	if s1.QueriesTotal != 233512 || s1.QueriesBlocked != 23496 || s1.PercentBlocked != 10.06 {
		t.Errorf("unexpected query stats: %+v", s1)
	}
	if s1.ActiveClients != 24 || s1.TotalClients != 31 || s1.DomainsOnBlocklist != 165606 {
		t.Errorf("unexpected client/gravity stats: %+v", s1)
	}
	if len(s1.TopBlockedDomains) != 5 {
		t.Fatalf("expected top blocked domains capped at 5, got %d", len(s1.TopBlockedDomains))
	}
	if s1.TopBlockedDomains[0].Domain != "ads1.example.com" || s1.TopBlockedDomains[0].Count != 500 {
		t.Errorf("unexpected first top blocked domain: %+v", s1.TopBlockedDomains[0])
	}
	if fp.authCalls.Load() != 1 || fp.summaryCalls.Load() != 1 {
		t.Errorf("expected 1 auth & 1 summary call, got auth=%d summary=%d", fp.authCalls.Load(), fp.summaryCalls.Load())
	}

	// Mutating returned slice must not corrupt cache.
	s1.TopBlockedDomains[0].Domain = "mutated.invalid"

	// Within TTL: served from cache without upstream requests.
	clockMu.Lock()
	now = now.Add(15 * time.Second)
	clockMu.Unlock()

	s2, err := client.Summary(context.Background())
	if err != nil {
		t.Fatalf("cached Summary: %v", err)
	}
	if !s2.Cached {
		t.Errorf("expected cached summary to have Cached=true")
	}
	if !s2.FetchedAt.Equal(s1.FetchedAt) {
		t.Errorf("expected cached FetchedAt=%v, got %v", s1.FetchedAt, s2.FetchedAt)
	}
	if s2.TopBlockedDomains[0].Domain != "ads1.example.com" {
		t.Errorf("cache was mutated by caller: got %q", s2.TopBlockedDomains[0].Domain)
	}
	if fp.summaryCalls.Load() != 1 {
		t.Errorf("expected cached hit to skip upstream call, got %d summary calls", fp.summaryCalls.Load())
	}

	// Past TTL: refetches summary while reusing valid SID.
	clockMu.Lock()
	now = now.Add(20 * time.Second)
	clockMu.Unlock()

	s3, err := client.Summary(context.Background())
	if err != nil {
		t.Fatalf("refreshed Summary: %v", err)
	}
	if s3.Cached {
		t.Errorf("expected refreshed summary to have Cached=false")
	}
	if fp.summaryCalls.Load() != 2 {
		t.Errorf("expected 2 summary calls after TTL expiry, got %d", fp.summaryCalls.Load())
	}
	if fp.authCalls.Load() != 1 {
		t.Errorf("expected SID reuse (1 auth call), got %d", fp.authCalls.Load())
	}
}

func TestClientReauthOn401(t *testing.T) {
	fp, srv := newFakePihole(t, "secret-pass")

	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	clock := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}

	client, err := pihole.NewClient(pihole.Config{
		BaseURL:  srv.URL,
		Password: "secret-pass",
		CacheTTL: 10 * time.Second,
		Now:      clock,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	if _, err := client.Summary(context.Background()); err != nil {
		t.Fatalf("initial Summary: %v", err)
	}
	if fp.authCalls.Load() != 1 {
		t.Fatalf("expected 1 auth call, got %d", fp.authCalls.Load())
	}

	// Rotate SID server-side to simulate expiry/eviction, then expire local cache.
	fp.mu.Lock()
	fp.validSID = "sid-2"
	fp.blocking = "disabled"
	fp.mu.Unlock()

	clockMu.Lock()
	now = now.Add(15 * time.Second)
	clockMu.Unlock()

	summary, err := client.Summary(context.Background())
	if err != nil {
		t.Fatalf("Summary after SID rotation: %v", err)
	}
	if summary.Blocking != "disabled" || summary.BlockingEnabled {
		t.Errorf("unexpected blocking status after re-auth: %q / %v", summary.Blocking, summary.BlockingEnabled)
	}
	if fp.authCalls.Load() != 2 {
		t.Errorf("expected re-auth (2 auth calls), got %d", fp.authCalls.Load())
	}
}

func TestClientBadPasswordAndNoSecretLeak(t *testing.T) {
	_, srv := newFakePihole(t, "real-secret-password")

	client, err := pihole.NewClient(pihole.Config{
		BaseURL:  srv.URL,
		Password: "wrong-password-sentinel",
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	_, err = client.Summary(context.Background())
	if !errors.Is(err, pihole.ErrAuthFailed) {
		t.Fatalf("expected ErrAuthFailed, got %v", err)
	}
	if strings.Contains(err.Error(), "wrong-password-sentinel") || strings.Contains(err.Error(), "sid-") {
		t.Errorf("error leaked secret: %v", err)
	}
}

func TestClientUpstreamError(t *testing.T) {
	fp, srv := newFakePihole(t, "secret-pass")
	fp.mu.Lock()
	fp.forceStatus = http.StatusInternalServerError
	fp.mu.Unlock()

	client, err := pihole.NewClient(pihole.Config{
		BaseURL:  srv.URL,
		Password: "secret-pass",
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	_, err = client.Summary(context.Background())
	if err == nil {
		t.Fatal("expected error for upstream 500")
	}
	var upErr *pihole.UpstreamError
	if !errors.As(err, &upErr) || upErr.StatusCode != http.StatusInternalServerError {
		t.Errorf("expected UpstreamError(500), got %v", err)
	}
	if strings.Contains(err.Error(), "secret-pass") || strings.Contains(err.Error(), "sid-1") {
		t.Errorf("error leaked secret: %v", err)
	}
}

func TestClientPasswordlessMode(t *testing.T) {
	fp, srv := newFakePihole(t, "")

	client, err := pihole.NewClient(pihole.Config{
		BaseURL: srv.URL,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	summary, err := client.Summary(context.Background())
	if err != nil {
		t.Fatalf("passwordless Summary: %v", err)
	}
	if fp.authCalls.Load() != 0 {
		t.Errorf("expected 0 auth calls in passwordless mode, got %d", fp.authCalls.Load())
	}
	if summary.QueriesTotal != 233512 {
		t.Errorf("unexpected total queries: %d", summary.QueriesTotal)
	}
}

func TestClientConcurrentReadsRaceFree(t *testing.T) {
	fp, srv := newFakePihole(t, "secret-pass")
	client, err := pihole.NewClient(pihole.Config{
		BaseURL:  srv.URL,
		Password: "secret-pass",
		CacheTTL: 30 * time.Second,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	var wg sync.WaitGroup
	errs := make(chan error, 12)
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := client.Summary(context.Background())
			if err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("concurrent Summary error: %v", err)
	}
	if fp.authCalls.Load() != 1 || fp.summaryCalls.Load() != 1 {
		t.Errorf("expected coalesced fetch (1 auth, 1 summary), got auth=%d summary=%d", fp.authCalls.Load(), fp.summaryCalls.Load())
	}
}

func TestNewClientValidation(t *testing.T) {
	for _, bad := range []string{"", "ftp://pi.hole", "not-a-url", "http://"} {
		if _, err := pihole.NewClient(pihole.Config{BaseURL: bad}); err == nil {
			t.Errorf("expected error for invalid BaseURL %q", bad)
		}
	}
}
