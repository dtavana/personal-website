package pihole

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultCacheTTL is the default in-memory TTL for Pi-hole summary responses.
	DefaultCacheTTL = 30 * time.Second

	// DefaultTopBlockedLimit bounds the number of top blocked domains returned.
	DefaultTopBlockedLimit = 5

	defaultHTTPTimeout = 5 * time.Second
	maxResponseBytes   = 1 << 20 // 1 MiB safety cap on upstream JSON payloads
)

var (
	// ErrAuthFailed indicates Pi-hole rejected authentication or an unauthenticated request.
	ErrAuthFailed = errors.New("pihole authentication failed")
)

// UpstreamError represents a non-2xx HTTP response from Pi-hole without leaking bodies or tokens.
type UpstreamError struct {
	Endpoint   string
	StatusCode int
}

func (e *UpstreamError) Error() string {
	return fmt.Sprintf("pihole upstream %s returned status %d", e.Endpoint, e.StatusCode)
}

// Config configures a Pi-hole v6 API client.
type Config struct {
	BaseURL         string
	Password        string
	CacheTTL        time.Duration
	TopBlockedLimit int
	HTTPClient      *http.Client
	Now             func() time.Time
}

// TopDomain represents a blocked domain and its blocked query count.
type TopDomain struct {
	Domain string `json:"domain" doc:"Blocked domain name" example:"telemetry.example.com"`
	Count  int64  `json:"count" doc:"Number of blocked queries for this domain" example:"142"`
}

// Summary represents the sanitized Pi-hole DNS and ad-blocking summary.
type Summary struct {
	Blocking           string      `json:"blocking" doc:"Current DNS blocking status (enabled, disabled, failed, or unknown)" example:"enabled"`
	BlockingEnabled    bool        `json:"blocking_enabled" doc:"Whether DNS blocking is currently enabled" example:"true"`
	QueriesTotal       int64       `json:"queries_total" doc:"Total DNS queries recorded" example:"23456"`
	QueriesBlocked     int64       `json:"queries_blocked" doc:"Total DNS queries blocked" example:"4321"`
	PercentBlocked     float64     `json:"percent_blocked" doc:"Percentage of DNS queries blocked" example:"18.42"`
	ActiveClients      int64       `json:"active_clients" doc:"Number of active DNS clients" example:"24"`
	TotalClients       int64       `json:"total_clients" doc:"Total known DNS clients" example:"31"`
	DomainsOnBlocklist int64       `json:"domains_on_blocklist" doc:"Number of domains on Pi-hole gravity blocklists" example:"165606"`
	TopBlockedDomains  []TopDomain `json:"top_blocked_domains" doc:"Top blocked domains (bounded)"`
	FetchedAt          time.Time   `json:"fetched_at" doc:"Timestamp when this summary was fetched from Pi-hole"`
	Cached             bool        `json:"cached" doc:"Whether this response was served from the in-memory cache" example:"false"`
}

// Client is a thread-safe Pi-hole v6 API client with SID session reuse and TTL caching.
type Client struct {
	baseURL    string
	password   string
	cacheTTL   time.Duration
	topLimit   int
	httpClient *http.Client
	now        func() time.Time

	sessionMu  sync.Mutex
	sid        string
	sidExpires time.Time

	fetchMu      sync.Mutex
	cacheMu      sync.RWMutex
	cached       *Summary
	cacheExpires time.Time
}

// NewClient validates cfg and returns a configured Pi-hole v6 API client.
func NewClient(cfg Config) (*Client, error) {
	rawURL := strings.TrimSpace(cfg.BaseURL)
	parsed, err := url.Parse(rawURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, errors.New("pihole base URL must be a valid http or https URL")
	}

	cacheTTL := cfg.CacheTTL
	if cacheTTL <= 0 {
		cacheTTL = DefaultCacheTTL
	}

	topLimit := cfg.TopBlockedLimit
	if topLimit <= 0 {
		topLimit = DefaultTopBlockedLimit
	}

	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{
			Timeout: defaultHTTPTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}

	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	return &Client{
		baseURL:    strings.TrimRight(rawURL, "/"),
		password:   cfg.Password,
		cacheTTL:   cacheTTL,
		topLimit:   topLimit,
		httpClient: httpClient,
		now:        nowFn,
	}, nil
}

// Summary returns the Pi-hole summary, serving from the in-memory TTL cache when fresh.
func (c *Client) Summary(ctx context.Context) (Summary, error) {
	if cached, ok := c.getCached(); ok {
		return cached, nil
	}

	c.fetchMu.Lock()
	defer c.fetchMu.Unlock()

	if cached, ok := c.getCached(); ok {
		return cached, nil
	}

	summary, err := c.fetchSummary(ctx)
	if err != nil {
		return Summary{}, err
	}

	summary.FetchedAt = c.now().UTC()
	summary.Cached = false

	c.setCached(summary)
	return cloneSummary(summary, false), nil
}

func (c *Client) getCached() (Summary, bool) {
	c.cacheMu.RLock()
	defer c.cacheMu.RUnlock()

	if c.cached == nil || !c.now().Before(c.cacheExpires) {
		return Summary{}, false
	}
	return cloneSummary(*c.cached, true), true
}

func (c *Client) setCached(s Summary) {
	c.cacheMu.Lock()
	defer c.cacheMu.Unlock()

	copied := cloneSummary(s, false)
	c.cached = &copied
	c.cacheExpires = s.FetchedAt.Add(c.cacheTTL)
}

func cloneSummary(s Summary, cached bool) Summary {
	out := s
	out.Cached = cached
	if s.TopBlockedDomains != nil {
		out.TopBlockedDomains = make([]TopDomain, len(s.TopBlockedDomains))
		copy(out.TopBlockedDomains, s.TopBlockedDomains)
	} else {
		out.TopBlockedDomains = []TopDomain{}
	}
	return out
}

type authRequest struct {
	Password string `json:"password"`
}

type authResponse struct {
	Session struct {
		Valid    bool   `json:"valid"`
		SID      string `json:"sid"`
		Validity int    `json:"validity"`
	} `json:"session"`
}

type statsSummaryResponse struct {
	Queries struct {
		Total          int64   `json:"total"`
		Blocked        int64   `json:"blocked"`
		PercentBlocked float64 `json:"percent_blocked"`
	} `json:"queries"`
	Clients struct {
		Active int64 `json:"active"`
		Total  int64 `json:"total"`
	} `json:"clients"`
	Gravity struct {
		DomainsBeingBlocked int64 `json:"domains_being_blocked"`
	} `json:"gravity"`
}

type dnsBlockingResponse struct {
	Blocking string `json:"blocking"`
}

type topDomainsResponse struct {
	Domains []struct {
		Domain string `json:"domain"`
		Count  int64  `json:"count"`
	} `json:"domains"`
}

func (c *Client) fetchSummary(ctx context.Context) (Summary, error) {
	// Warm the session once before issuing concurrent read requests to avoid
	// unnecessary auth contention on cold start.
	if _, err := c.ensureSID(ctx, ""); err != nil {
		return Summary{}, err
	}

	var (
		stats    statsSummaryResponse
		blocking dnsBlockingResponse
		top      topDomainsResponse

		statsErr    error
		blockingErr error
		topErr      error

		wg sync.WaitGroup
	)

	wg.Add(3)
	go func() {
		defer wg.Done()
		statsErr = c.doGetJSON(ctx, "/api/stats/summary", "/api/stats/summary", &stats)
	}()
	go func() {
		defer wg.Done()
		blockingErr = c.doGetJSON(ctx, "/api/dns/blocking", "/api/dns/blocking", &blocking)
	}()
	go func() {
		defer wg.Done()
		path := fmt.Sprintf("/api/stats/top_domains?blocked=true&count=%d", c.topLimit)
		topErr = c.doGetJSON(ctx, path, "/api/stats/top_domains", &top)
	}()
	wg.Wait()

	if err := errors.Join(statsErr, blockingErr, topErr); err != nil {
		return Summary{}, err
	}

	blockingStatus := strings.ToLower(strings.TrimSpace(blocking.Blocking))
	if blockingStatus == "" {
		blockingStatus = "unknown"
	}

	domains := make([]TopDomain, 0, min(len(top.Domains), c.topLimit))
	for _, d := range top.Domains {
		if len(domains) >= c.topLimit {
			break
		}
		if d.Domain == "" {
			continue
		}
		domains = append(domains, TopDomain{
			Domain: d.Domain,
			Count:  d.Count,
		})
	}

	return Summary{
		Blocking:           blockingStatus,
		BlockingEnabled:    blockingStatus == "enabled",
		QueriesTotal:       stats.Queries.Total,
		QueriesBlocked:     stats.Queries.Blocked,
		PercentBlocked:     math.Round(stats.Queries.PercentBlocked*100) / 100,
		ActiveClients:      stats.Clients.Active,
		TotalClients:       stats.Clients.Total,
		DomainsOnBlocklist: stats.Gravity.DomainsBeingBlocked,
		TopBlockedDomains:  domains,
	}, nil
}

// ensureSID returns a valid cached Pi-hole v6 SID or acquires a new one via /api/auth.
// When failedSID is non-empty, the matching cached SID is replaced; if another goroutine
// has already refreshed it, the newer SID is reused without re-authenticating.
func (c *Client) ensureSID(ctx context.Context, failedSID string) (string, error) {
	if c.password == "" {
		return "", nil
	}

	c.sessionMu.Lock()
	defer c.sessionMu.Unlock()

	now := c.now()
	if c.sid != "" && now.Before(c.sidExpires) {
		if failedSID == "" || c.sid != failedSID {
			return c.sid, nil
		}
	}

	sid, validity, err := c.authenticate(ctx)
	if err != nil {
		return "", err
	}

	c.sid = sid
	if sid == "" {
		c.sidExpires = time.Time{}
		return "", nil
	}

	ttl := 5 * time.Minute
	if validity > 0 {
		rawTTL := time.Duration(validity) * time.Second
		buffer := 30 * time.Second
		if rawTTL/2 < buffer {
			buffer = rawTTL / 2
		}
		ttl = rawTTL - buffer
	}
	c.sidExpires = now.Add(ttl)
	return c.sid, nil
}

func (c *Client) authenticate(ctx context.Context) (string, int, error) {
	payload, err := json.Marshal(authRequest{Password: c.password})
	if err != nil {
		return "", 0, errors.New("failed to encode pihole auth request")
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/api/auth", bytes.NewReader(payload))
	if err != nil {
		return "", 0, errors.New("failed to build pihole auth request")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", 0, errors.New("pihole auth request failed")
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return "", 0, ErrAuthFailed
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", 0, &UpstreamError{Endpoint: "/api/auth", StatusCode: resp.StatusCode}
	}

	var parsed authResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(&parsed); err != nil {
		return "", 0, errors.New("failed to decode pihole auth response")
	}
	if !parsed.Session.Valid {
		return "", 0, ErrAuthFailed
	}
	return parsed.Session.SID, parsed.Session.Validity, nil
}

func (c *Client) doGetJSON(ctx context.Context, pathWithQuery, endpointLabel string, out any) error {
	sid, err := c.ensureSID(ctx, "")
	if err != nil {
		return err
	}

	status, err := c.doSingleGet(ctx, pathWithQuery, endpointLabel, sid, out)
	if err != nil {
		return err
	}

	if status == http.StatusUnauthorized {
		if c.password == "" {
			return ErrAuthFailed
		}
		refreshedSID, authErr := c.ensureSID(ctx, sid)
		if authErr != nil {
			return authErr
		}
		retryStatus, retryErr := c.doSingleGet(ctx, pathWithQuery, endpointLabel, refreshedSID, out)
		if retryErr != nil {
			return retryErr
		}
		if retryStatus == http.StatusUnauthorized {
			return ErrAuthFailed
		}
		status = retryStatus
	}

	if status < 200 || status >= 300 {
		return &UpstreamError{Endpoint: endpointLabel, StatusCode: status}
	}
	return nil
}

func (c *Client) doSingleGet(ctx context.Context, pathWithQuery, endpointLabel, sid string, out any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+pathWithQuery, nil)
	if err != nil {
		return 0, fmt.Errorf("failed to build pihole request for %s", endpointLabel)
	}
	req.Header.Set("Accept", "application/json")
	if sid != "" {
		req.Header.Set("X-FTL-SID", sid)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("pihole request to %s failed", endpointLabel)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		if err := json.NewDecoder(io.LimitReader(resp.Body, maxResponseBytes)).Decode(out); err != nil {
			return resp.StatusCode, fmt.Errorf("failed to decode pihole response from %s", endpointLabel)
		}
	} else {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponseBytes))
	}

	return resp.StatusCode, nil
}
