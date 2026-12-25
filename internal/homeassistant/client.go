package homeassistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultCacheTTL is the default in-memory snapshot TTL.
	DefaultCacheTTL = 30 * time.Second
	// DefaultTimeout is the default upstream HTTP request timeout.
	DefaultTimeout = 5 * time.Second
	// DefaultLowBatteryThreshold is the default percentage at or below which
	// battery sensors are reported in Summary.LowBattery.
	DefaultLowBatteryThreshold = 20.0

	maxResponseBytes = 16 << 20 // 16 MiB safety cap for /api/states payloads
)

var (
	// ErrNotConfigured indicates that Home Assistant URL or token is missing.
	ErrNotConfigured = errors.New("home assistant client is not configured")
	// ErrUnauthorized indicates that Home Assistant rejected the bearer token.
	ErrUnauthorized = errors.New("home assistant authentication failed")
	// ErrUpstream indicates a transport, status, or decoding failure talking to Home Assistant.
	ErrUpstream = errors.New("home assistant upstream request failed")
)

// Config configures a strictly read-only Home Assistant REST API client.
type Config struct {
	BaseURL             string
	Token               string
	Entities            []string
	LowBatteryThreshold float64
	CacheTTL            time.Duration
	HTTPClient          *http.Client
	Now                 func() time.Time
}

// Entity is a sanitized, read-only representation of an allowlisted Home Assistant entity.
type Entity struct {
	EntityID          string    `json:"entity_id" example:"climate.thermostat" doc:"Home Assistant entity ID"`
	Domain            string    `json:"domain" example:"climate" doc:"Entity domain derived from entity_id"`
	FriendlyName      string    `json:"friendly_name" example:"Living Room Thermostat" doc:"Human-readable entity name"`
	State             string    `json:"state" example:"heat" doc:"Current entity state"`
	UnitOfMeasurement string    `json:"unit_of_measurement,omitempty" example:"°F" doc:"Unit of measurement, if reported"`
	DeviceClass       string    `json:"device_class,omitempty" example:"temperature" doc:"Home Assistant device_class attribute, if reported"`
	LastUpdated       time.Time `json:"last_updated" example:"2026-12-25T18:30:00Z" doc:"Timestamp when the entity state was last updated"`
}

// LowBatteryDevice represents a battery sensor reporting a level at or below the alert threshold.
type LowBatteryDevice struct {
	EntityID     string    `json:"entity_id" example:"sensor.front_door_lock_battery" doc:"Home Assistant battery sensor entity ID"`
	FriendlyName string    `json:"friendly_name" example:"Front Door Lock Battery" doc:"Human-readable device name"`
	Level        float64   `json:"level" example:"12" doc:"Reported battery percentage"`
	Threshold    float64   `json:"threshold" example:"20" doc:"Configured low-battery alert threshold"`
	LastUpdated  time.Time `json:"last_updated" example:"2026-12-25T18:30:00Z" doc:"Timestamp when the battery level was last updated"`
}

// Summary is a curated, read-only snapshot of Home Assistant state.
type Summary struct {
	Entities   []Entity           `json:"entities" doc:"Allowlisted entity states sorted by entity_id"`
	LowBattery []LowBatteryDevice `json:"low_battery" doc:"Battery sensors (device_class: battery) at or below the low-battery threshold"`
	FetchedAt  time.Time          `json:"fetched_at" example:"2026-12-25T18:30:05Z" doc:"Timestamp when this snapshot was fetched from Home Assistant"`
	Cached     bool               `json:"cached" example:"false" doc:"True when served from the in-memory TTL cache"`
}

// haState intentionally decodes only non-sensitive fields so arbitrary attributes
// (such as GPS coordinates, access tokens, or media URLs) are never retained.
type haState struct {
	EntityID    string       `json:"entity_id"`
	State       string       `json:"state"`
	Attributes  haAttributes `json:"attributes"`
	LastUpdated time.Time    `json:"last_updated"`
}

type haAttributes struct {
	FriendlyName      string `json:"friendly_name"`
	UnitOfMeasurement string `json:"unit_of_measurement"`
	DeviceClass       string `json:"device_class"`
}

// Client is a thread-safe, strictly read-only Home Assistant API client with TTL caching.
// It only ever issues HTTP GET requests to /api/states.
type Client struct {
	statesURL           string
	token               string
	allowlist           map[string]struct{}
	lowBatteryThreshold float64
	cacheTTL            time.Duration
	httpClient          *http.Client
	now                 func() time.Time

	fetchMu   sync.Mutex
	mu        sync.RWMutex
	cached    *Summary
	expiresAt time.Time
}

// NewClient constructs a read-only Home Assistant client.
// It returns ErrNotConfigured when BaseURL or Token is empty.
func NewClient(cfg Config) (*Client, error) {
	rawURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	token := strings.TrimSpace(cfg.Token)
	if rawURL == "" || token == "" {
		return nil, ErrNotConfigured
	}

	parsed, err := url.Parse(rawURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, fmt.Errorf("invalid home assistant base URL: must be an http or https URL")
	}
	parsed.RawQuery = ""
	parsed.Fragment = ""
	statesURL := strings.TrimRight(parsed.String(), "/") + "/api/states"

	threshold := cfg.LowBatteryThreshold
	if threshold == 0 {
		threshold = DefaultLowBatteryThreshold
	}
	if threshold < 0 || threshold > 100 {
		return nil, fmt.Errorf("invalid low battery threshold %v: must be between 0 and 100", threshold)
	}

	cacheTTL := cfg.CacheTTL
	if cacheTTL <= 0 {
		cacheTTL = DefaultCacheTTL
	}

	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{
			Timeout: DefaultTimeout,
			// Never follow redirects so the bearer token cannot be forwarded to another host.
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}

	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	allowlist := make(map[string]struct{}, len(cfg.Entities))
	for _, id := range ParseEntityList(strings.Join(cfg.Entities, ",")) {
		allowlist[id] = struct{}{}
	}

	return &Client{
		statesURL:           statesURL,
		token:               token,
		allowlist:           allowlist,
		lowBatteryThreshold: threshold,
		cacheTTL:            cacheTTL,
		httpClient:          httpClient,
		now:                 nowFn,
	}, nil
}

// ParseEntityList parses a comma-separated list of entity IDs, normalizing
// whitespace and casing and removing empty entries and duplicates.
func ParseEntityList(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	seen := make(map[string]struct{}, len(parts))
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		id := strings.ToLower(strings.TrimSpace(part))
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// GetSummary returns a cached or freshly fetched read-only snapshot from Home Assistant.
func (c *Client) GetSummary(ctx context.Context) (Summary, error) {
	if c == nil || c.statesURL == "" || c.token == "" {
		return Summary{}, ErrNotConfigured
	}

	if snap, ok := c.readCache(); ok {
		return snap, nil
	}

	// Serialize upstream refreshes so concurrent callers on a cold/expired cache
	// share a single GET /api/states call.
	c.fetchMu.Lock()
	defer c.fetchMu.Unlock()

	if snap, ok := c.readCache(); ok {
		return snap, nil
	}

	states, err := c.fetchStates(ctx)
	if err != nil {
		return Summary{}, err
	}

	fetchedAt := c.now().UTC()
	summary := c.buildSummary(states, fetchedAt)

	stored := cloneSummary(summary)
	c.mu.Lock()
	c.cached = &stored
	c.expiresAt = fetchedAt.Add(c.cacheTTL)
	c.mu.Unlock()

	return cloneSummary(summary), nil
}

func (c *Client) readCache() (Summary, bool) {
	now := c.now().UTC()
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.cached == nil || !now.Before(c.expiresAt) {
		return Summary{}, false
	}
	snap := cloneSummary(*c.cached)
	snap.Cached = true
	return snap, true
}

func (c *Client) fetchStates(ctx context.Context) ([]haState, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.statesURL, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: build request: %v", ErrUpstream, err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		// Never expose raw bearer token or request headers in errors.
		return nil, fmt.Errorf("%w: request failed", ErrUpstream)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()

	switch resp.StatusCode {
	case http.StatusOK:
		// proceed to decode
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, fmt.Errorf("%w: status %d", ErrUnauthorized, resp.StatusCode)
	default:
		return nil, fmt.Errorf("%w: status %d", ErrUpstream, resp.StatusCode)
	}

	limited := io.LimitReader(resp.Body, maxResponseBytes+1)
	body, err := io.ReadAll(limited)
	if err != nil {
		return nil, fmt.Errorf("%w: read response body", ErrUpstream)
	}
	if len(body) > maxResponseBytes {
		return nil, fmt.Errorf("%w: response exceeds size limit", ErrUpstream)
	}

	var states []haState
	if err := json.Unmarshal(body, &states); err != nil {
		return nil, fmt.Errorf("%w: invalid JSON response", ErrUpstream)
	}
	return states, nil
}

func (c *Client) buildSummary(states []haState, fetchedAt time.Time) Summary {
	entities := make([]Entity, 0, len(c.allowlist))
	lowBattery := make([]LowBatteryDevice, 0)

	for _, raw := range states {
		id := strings.ToLower(strings.TrimSpace(raw.EntityID))
		if id == "" {
			continue
		}
		domain, _, _ := strings.Cut(id, ".")
		friendlyName := strings.TrimSpace(raw.Attributes.FriendlyName)
		if friendlyName == "" {
			friendlyName = id
		}

		if _, allowed := c.allowlist[id]; allowed {
			entities = append(entities, Entity{
				EntityID:          id,
				Domain:            domain,
				FriendlyName:      friendlyName,
				State:             raw.State,
				UnitOfMeasurement: raw.Attributes.UnitOfMeasurement,
				DeviceClass:       raw.Attributes.DeviceClass,
				LastUpdated:       raw.LastUpdated.UTC(),
			})
		}

		if domain == "sensor" && strings.EqualFold(raw.Attributes.DeviceClass, "battery") {
			unit := strings.TrimSpace(raw.Attributes.UnitOfMeasurement)
			if unit != "" && unit != "%" {
				continue
			}
			level, err := strconv.ParseFloat(strings.TrimSpace(raw.State), 64)
			if err != nil || level < 0 || level > 100 {
				continue
			}
			if level <= c.lowBatteryThreshold {
				lowBattery = append(lowBattery, LowBatteryDevice{
					EntityID:     id,
					FriendlyName: friendlyName,
					Level:        level,
					Threshold:    c.lowBatteryThreshold,
					LastUpdated:  raw.LastUpdated.UTC(),
				})
			}
		}
	}

	sort.Slice(entities, func(i, j int) bool {
		return entities[i].EntityID < entities[j].EntityID
	})
	sort.Slice(lowBattery, func(i, j int) bool {
		if lowBattery[i].Level != lowBattery[j].Level {
			return lowBattery[i].Level < lowBattery[j].Level
		}
		return lowBattery[i].EntityID < lowBattery[j].EntityID
	})

	return Summary{
		Entities:   entities,
		LowBattery: lowBattery,
		FetchedAt:  fetchedAt,
		Cached:     false,
	}
}

func cloneSummary(s Summary) Summary {
	entities := make([]Entity, len(s.Entities))
	copy(entities, s.Entities)
	lowBattery := make([]LowBatteryDevice, len(s.LowBattery))
	copy(lowBattery, s.LowBattery)
	return Summary{
		Entities:   entities,
		LowBattery: lowBattery,
		FetchedAt:  s.FetchedAt,
		Cached:     s.Cached,
	}
}
