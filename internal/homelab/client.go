package homelab

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// DefaultCacheTTL is the default in-memory TTL for cached homelab summaries.
	DefaultCacheTTL = 30 * time.Second
	// DefaultQueryTimeout is the default bounded timeout for Prometheus queries.
	DefaultQueryTimeout = 5 * time.Second

	maxResponseBytes = 4 << 20 // 4 MiB safety cap for Prometheus responses.
	maxAlerts        = 50
)

const (
	queryNodeReady       = `kube_node_status_condition{condition="Ready"}`
	queryNodeCPU         = `100 * (1 - avg by (instance) (rate(node_cpu_seconds_total{mode="idle"}[5m])))`
	queryNodeMemory      = `100 * (1 - (node_memory_MemAvailable_bytes / node_memory_MemTotal_bytes))`
	queryNodeTemps       = `max by (instance) (node_hwmon_temp_celsius)`
	queryLonghornRobust  = `longhorn_volume_robustness`
	queryLonghornCap     = `sum(longhorn_node_storage_capacity_bytes)`
	queryLonghornUsed    = `sum(longhorn_node_storage_usage_bytes)`
	queryFluxReady       = `gotk_reconcile_condition{kind=~"Kustomization|HelmRelease",type="Ready"}`
	queryCNPGCollectorUp = `cnpg_collector_up`
	queryFiringAlerts    = `ALERTS{alertstate="firing"}`
)

// Config configures a Prometheus-backed homelab summary Client.
type Config struct {
	BaseURL      string
	CacheTTL     time.Duration
	QueryTimeout time.Duration
	HTTPClient   *http.Client
	Logger       *slog.Logger
}

// Client queries Prometheus concurrently and caches aggregated health summaries in memory.
type Client struct {
	baseURL      string
	cacheTTL     time.Duration
	queryTimeout time.Duration
	httpClient   *http.Client
	logger       *slog.Logger
	now          func() time.Time

	mu            sync.Mutex
	cachedSummary *Summary
	expiresAt     time.Time
}

// NewClient constructs a new Client. BaseURL must be an absolute http or https URL.
func NewClient(cfg Config) (*Client, error) {
	raw := strings.TrimSpace(cfg.BaseURL)
	if raw == "" {
		return nil, errors.New("prometheus base URL is required")
	}

	parsed, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("invalid prometheus base URL")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" || parsed.Host == "" {
		return nil, errors.New("prometheus base URL must use http or https with a host")
	}
	// Never retain embedded userinfo or query/fragment components.
	parsed.User = nil
	parsed.RawQuery = ""
	parsed.Fragment = ""
	normalized := strings.TrimRight(parsed.String(), "/")

	cacheTTL := cfg.CacheTTL
	if cacheTTL <= 0 {
		cacheTTL = DefaultCacheTTL
	}
	queryTimeout := cfg.QueryTimeout
	if queryTimeout <= 0 {
		queryTimeout = DefaultQueryTimeout
	}

	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: queryTimeout}
	}

	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}

	return &Client{
		baseURL:      normalized,
		cacheTTL:     cacheTTL,
		queryTimeout: queryTimeout,
		httpClient:   httpClient,
		logger:       logger,
		now:          time.Now,
	}, nil
}

// Summary returns the cached homelab summary if still fresh, otherwise fetches
// a new snapshot from Prometheus concurrently within the configured timeout.
func (c *Client) Summary(ctx context.Context) (*Summary, error) {
	now := c.now()
	c.mu.Lock()
	if c.cachedSummary != nil && now.Before(c.expiresAt) {
		cloned := cloneSummary(c.cachedSummary)
		cloned.Cached = true
		c.mu.Unlock()
		return cloned, nil
	}
	c.mu.Unlock()

	qCtx, cancel := context.WithTimeout(ctx, c.queryTimeout)
	defer cancel()

	summary, err := c.fetch(qCtx)
	if err != nil {
		return nil, err
	}

	// Skip caching partial upstream failures so transient blips recover immediately.
	if len(summary.DegradedSections) == 0 {
		c.mu.Lock()
		c.cachedSummary = cloneSummary(summary)
		c.expiresAt = summary.FetchedAt.Add(c.cacheTTL)
		c.mu.Unlock()
	}

	return cloneSummary(summary), nil
}

type queryResult struct {
	samples []promSample
	err     error
}

func (c *Client) fetch(ctx context.Context) (*Summary, error) {
	var (
		nodeReadyRes      queryResult
		nodeCPURes        queryResult
		nodeMemRes        queryResult
		nodeTempRes       queryResult
		longhornRobustRes queryResult
		longhornCapRes    queryResult
		longhornUsedRes   queryResult
		fluxReadyRes      queryResult
		cnpgRes           queryResult
		alertsRes         queryResult
	)

	jobs := []struct {
		query string
		dest  *queryResult
	}{
		{queryNodeReady, &nodeReadyRes},
		{queryNodeCPU, &nodeCPURes},
		{queryNodeMemory, &nodeMemRes},
		{queryNodeTemps, &nodeTempRes},
		{queryLonghornRobust, &longhornRobustRes},
		{queryLonghornCap, &longhornCapRes},
		{queryLonghornUsed, &longhornUsedRes},
		{queryFluxReady, &fluxReadyRes},
		{queryCNPGCollectorUp, &cnpgRes},
		{queryFiringAlerts, &alertsRes},
	}

	var wg sync.WaitGroup
	wg.Add(len(jobs))
	for _, job := range jobs {
		go func(q string, dest *queryResult) {
			defer wg.Done()
			samples, err := c.queryInstant(ctx, q)
			*dest = queryResult{samples: samples, err: err}
		}(job.query, job.dest)
	}
	wg.Wait()

	// If every query failed with an upstream error, treat Prometheus as unavailable.
	errCount := 0
	for _, job := range jobs {
		if job.dest.err != nil {
			errCount++
		}
	}
	if errCount == len(jobs) {
		return nil, errors.New("all prometheus queries failed")
	}

	summary := &Summary{
		Alerts: AlertsSummary{
			Alerts: []Alert{},
		},
		FetchedAt: c.now().UTC(),
		Cached:    false,
	}

	degraded := make(map[string]struct{})

	// Cluster / nodes
	if nodeReadyRes.err != nil || nodeCPURes.err != nil || nodeMemRes.err != nil || nodeTempRes.err != nil {
		degraded["cluster"] = struct{}{}
	}
	cluster := buildClusterSummary(nodeReadyRes, nodeCPURes, nodeMemRes, nodeTempRes)
	if cluster != nil {
		summary.Cluster = cluster
	}
	if cluster == nil || cluster.NodeCount == 0 {
		degraded["cluster"] = struct{}{}
	}

	// Storage / Longhorn
	if longhornRobustRes.err != nil || longhornCapRes.err != nil || longhornUsedRes.err != nil {
		degraded["storage"] = struct{}{}
	}
	summary.Storage = buildStorageSummary(longhornRobustRes, longhornCapRes, longhornUsedRes)

	// GitOps / Flux
	if fluxReadyRes.err != nil {
		degraded["gitops"] = struct{}{}
	}
	summary.GitOps = buildGitOpsSummary(fluxReadyRes)

	// Database / CloudNativePG
	if cnpgRes.err != nil {
		degraded["database"] = struct{}{}
	}
	summary.Database = buildDatabaseSummary(cnpgRes)

	// Alerts
	if alertsRes.err != nil {
		degraded["alerts"] = struct{}{}
	} else {
		summary.Alerts = buildAlertsSummary(alertsRes.samples)
	}

	if len(degraded) > 0 {
		sections := make([]string, 0, len(degraded))
		for s := range degraded {
			sections = append(sections, s)
		}
		slices.Sort(sections)
		summary.DegradedSections = sections
	}

	summary.Status = computeOverallStatus(summary)
	return summary, nil
}

func buildClusterSummary(readyRes, cpuRes, memRes, tempRes queryResult) *ClusterSummary {
	nodes := make(map[string]bool)
	if readyRes.err == nil {
		for _, s := range readyRes.samples {
			val, ok := s.floatVal()
			if !ok || val != 1 {
				continue
			}
			node := s.Metric["node"]
			if node == "" {
				continue
			}
			isReady := strings.EqualFold(s.Metric["status"], "true")
			if prev, exists := nodes[node]; !exists || (isReady && !prev) {
				nodes[node] = isReady
			}
		}
	}

	var cpuAvg *float64
	if cpuRes.err == nil {
		cpuAvg = meanSampleValue(cpuRes.samples, 2)
	}

	var memAvg *float64
	if memRes.err == nil {
		memAvg = meanSampleValue(memRes.samples, 2)
	}

	var temps []NodeTemperature
	if tempRes.err == nil && len(tempRes.samples) > 0 {
		temps = make([]NodeTemperature, 0, len(tempRes.samples))
		for _, s := range tempRes.samples {
			val, ok := s.floatVal()
			if !ok {
				continue
			}
			node := s.Metric["instance"]
			if node == "" {
				node = s.Metric["node"]
			}
			if node == "" {
				continue
			}
			temps = append(temps, NodeTemperature{
				Node:    node,
				Celsius: roundTo(val, 1),
			})
		}
		slices.SortFunc(temps, func(a, b NodeTemperature) int {
			return cmp.Compare(a.Node, b.Node)
		})
	}

	if len(nodes) == 0 && cpuAvg == nil && memAvg == nil && len(temps) == 0 {
		return nil
	}

	readyCount := 0
	for _, ready := range nodes {
		if ready {
			readyCount++
		}
	}

	return &ClusterSummary{
		NodeCount:                len(nodes),
		ReadyCount:               readyCount,
		CPUUtilizationPercent:    cpuAvg,
		MemoryUtilizationPercent: memAvg,
		NodeTemperaturesCelsius:  temps,
	}
}

func buildStorageSummary(robustRes, capRes, usedRes queryResult) *StorageSummary {
	volStates := make(map[string]string)
	if robustRes.err == nil {
		for _, s := range robustRes.samples {
			val, ok := s.floatVal()
			if !ok || val != 1 {
				continue
			}
			key := s.Metric["volume"]
			if key == "" {
				key = s.Metric["pvc_namespace"] + "/" + s.Metric["pvc"]
			}
			if key == "" || key == "/" {
				continue
			}
			state := normalizeVolumeState(s.Metric["state"])
			if prev, exists := volStates[key]; !exists || volumeStateSeverity(state) > volumeStateSeverity(prev) {
				volStates[key] = state
			}
		}
	}

	var capBytes *int64
	if capRes.err == nil {
		if v, ok := firstSampleValue(capRes.samples); ok && v >= 0 {
			b := int64(math.Round(v))
			capBytes = &b
		}
	}

	var usedBytes *int64
	if usedRes.err == nil {
		if v, ok := firstSampleValue(usedRes.samples); ok && v >= 0 {
			b := int64(math.Round(v))
			usedBytes = &b
		}
	}

	if len(volStates) == 0 && capBytes == nil && usedBytes == nil {
		return nil
	}

	summary := &StorageSummary{
		VolumeCount:   len(volStates),
		CapacityBytes: capBytes,
		UsedBytes:     usedBytes,
	}
	for _, state := range volStates {
		switch state {
		case "healthy":
			summary.HealthyVolumes++
		case "degraded":
			summary.DegradedVolumes++
		case "faulted":
			summary.FaultedVolumes++
		default:
			summary.UnknownVolumes++
		}
	}

	if capBytes != nil && usedBytes != nil && *capBytes > 0 {
		pct := roundTo(100*float64(*usedBytes)/float64(*capBytes), 2)
		summary.UtilizationPercent = &pct
	}

	return summary
}

func normalizeVolumeState(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "healthy":
		return "healthy"
	case "degraded":
		return "degraded"
	case "faulted":
		return "faulted"
	default:
		return "unknown"
	}
}

func volumeStateSeverity(state string) int {
	switch state {
	case "faulted":
		return 3
	case "degraded":
		return 2
	case "unknown":
		return 1
	case "healthy":
		return 0
	default:
		return 1
	}
}

func buildGitOpsSummary(fluxRes queryResult) *GitOpsSummary {
	if fluxRes.err != nil || len(fluxRes.samples) == 0 {
		return nil
	}

	// Deduplicate by kind/namespace/name keeping worst status (False > Unknown > True).
	type resourceKey struct {
		kind      string
		namespace string
		name      string
	}
	statuses := make(map[resourceKey]string)
	for _, s := range fluxRes.samples {
		val, ok := s.floatVal()
		if !ok || val != 1 {
			continue
		}
		kind := s.Metric["kind"]
		if kind != "Kustomization" && kind != "HelmRelease" {
			continue
		}
		key := resourceKey{
			kind:      kind,
			namespace: s.Metric["namespace"],
			name:      s.Metric["name"],
		}
		status := normalizeReadyStatus(s.Metric["status"])
		if prev, exists := statuses[key]; !exists || readyStatusSeverity(status) > readyStatusSeverity(prev) {
			statuses[key] = status
		}
	}

	if len(statuses) == 0 {
		return nil
	}

	out := &GitOpsSummary{}
	for key, status := range statuses {
		var bucket *ResourceHealthCount
		if key.kind == "Kustomization" {
			bucket = &out.Kustomizations
		} else {
			bucket = &out.HelmReleases
		}
		bucket.Total++
		switch status {
		case "true":
			bucket.Ready++
		case "false":
			bucket.Failed++
		default:
			bucket.Unknown++
		}
	}
	return out
}

func normalizeReadyStatus(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true":
		return "true"
	case "false":
		return "false"
	default:
		return "unknown"
	}
}

func readyStatusSeverity(status string) int {
	switch status {
	case "false":
		return 2
	case "unknown":
		return 1
	case "true":
		return 0
	default:
		return 1
	}
}

func buildDatabaseSummary(cnpgRes queryResult) *DatabaseSummary {
	if cnpgRes.err != nil || len(cnpgRes.samples) == 0 {
		return nil
	}

	type clusterKey struct {
		namespace string
		name      string
	}
	type clusterState struct {
		instances map[string]bool
	}
	clusters := make(map[clusterKey]*clusterState)

	for i, s := range cnpgRes.samples {
		val, ok := s.floatVal()
		if !ok {
			continue
		}
		name := s.Metric["cluster"]
		if name == "" {
			name = s.Metric["name"]
		}
		if name == "" {
			continue
		}
		ns := s.Metric["namespace"]
		if ns == "" {
			ns = s.Metric["exported_namespace"]
		}
		inst := s.Metric["pod"]
		if inst == "" {
			inst = s.Metric["instance"]
		}
		if inst == "" {
			inst = strconv.Itoa(i)
		}

		key := clusterKey{namespace: ns, name: name}
		st, exists := clusters[key]
		if !exists {
			st = &clusterState{instances: make(map[string]bool)}
			clusters[key] = st
		}
		st.instances[inst] = (val == 1)
	}

	if len(clusters) == 0 {
		return nil
	}

	out := make([]DatabaseCluster, 0, len(clusters))
	for key, st := range clusters {
		ready := 0
		for _, up := range st.instances {
			if up {
				ready++
			}
		}
		total := len(st.instances)
		out = append(out, DatabaseCluster{
			Name:           key.name,
			Namespace:      key.namespace,
			Ready:          total > 0 && ready == total,
			Instances:      total,
			ReadyInstances: ready,
		})
	}
	slices.SortFunc(out, func(a, b DatabaseCluster) int {
		if c := cmp.Compare(a.Namespace, b.Namespace); c != 0 {
			return c
		}
		return cmp.Compare(a.Name, b.Name)
	})

	return &DatabaseSummary{Clusters: out}
}

func buildAlertsSummary(samples []promSample) AlertsSummary {
	type alertKey struct {
		name      string
		severity  string
		namespace string
	}
	seen := make(map[alertKey]struct{})
	alerts := make([]Alert, 0)

	for _, s := range samples {
		val, ok := s.floatVal()
		if !ok || val != 1 {
			continue
		}
		name := strings.TrimSpace(s.Metric["alertname"])
		if name == "" || name == "Watchdog" {
			continue
		}
		sev := strings.ToLower(strings.TrimSpace(s.Metric["severity"]))
		ns := strings.TrimSpace(s.Metric["namespace"])
		key := alertKey{name: name, severity: sev, namespace: ns}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		alerts = append(alerts, Alert{
			AlertName: name,
			Severity:  sev,
			Namespace: ns,
		})
	}

	slices.SortFunc(alerts, func(a, b Alert) int {
		if c := cmp.Compare(alertSeverityRank(a.Severity), alertSeverityRank(b.Severity)); c != 0 {
			return c
		}
		if c := cmp.Compare(a.AlertName, b.AlertName); c != 0 {
			return c
		}
		return cmp.Compare(a.Namespace, b.Namespace)
	})

	total := len(alerts)
	if len(alerts) > maxAlerts {
		alerts = alerts[:maxAlerts]
	}
	return AlertsSummary{
		FiringCount: total,
		Alerts:      alerts,
	}
}

func alertSeverityRank(sev string) int {
	switch sev {
	case "critical":
		return 0
	case "warning":
		return 1
	case "info":
		return 2
	default:
		return 3
	}
}

func computeOverallStatus(s *Summary) string {
	// Critical conditions -> error.
	if s.Cluster != nil && s.Cluster.NodeCount > 0 && s.Cluster.ReadyCount == 0 {
		return StatusError
	}
	if s.Storage != nil && s.Storage.FaultedVolumes > 0 {
		return StatusError
	}
	for _, a := range s.Alerts.Alerts {
		if a.Severity == "critical" {
			return StatusError
		}
	}

	// Degraded conditions.
	if len(s.DegradedSections) > 0 {
		return StatusDegraded
	}
	if s.Cluster != nil && s.Cluster.ReadyCount < s.Cluster.NodeCount {
		return StatusDegraded
	}
	if s.Storage != nil && (s.Storage.DegradedVolumes > 0 || s.Storage.UnknownVolumes > 0) {
		return StatusDegraded
	}
	if s.GitOps != nil {
		if s.GitOps.Kustomizations.Failed > 0 || s.GitOps.Kustomizations.Unknown > 0 ||
			s.GitOps.HelmReleases.Failed > 0 || s.GitOps.HelmReleases.Unknown > 0 {
			return StatusDegraded
		}
	}
	if s.Database != nil {
		for _, db := range s.Database.Clusters {
			if !db.Ready {
				return StatusDegraded
			}
		}
	}
	if s.Alerts.FiringCount > 0 {
		return StatusDegraded
	}

	return StatusOK
}

type promResponse struct {
	Status string   `json:"status"`
	Data   promData `json:"data"`
}

type promData struct {
	ResultType string       `json:"resultType"`
	Result     []promSample `json:"result"`
}

type promSample struct {
	Metric map[string]string `json:"metric"`
	Value  []json.RawMessage `json:"value"`
}

func (s promSample) floatVal() (float64, bool) {
	if len(s.Value) < 2 {
		return 0, false
	}
	var raw string
	if err := json.Unmarshal(s.Value[1], &raw); err != nil {
		return 0, false
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func (c *Client) queryInstant(ctx context.Context, query string) ([]promSample, error) {
	endpoint := c.baseURL + "/api/v1/query?query=" + url.QueryEscape(query)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, errors.New("failed to build prometheus request")
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, errors.New("prometheus request failed")
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, errors.New("failed to read prometheus response")
	}

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("prometheus returned HTTP %d", resp.StatusCode)
	}

	var parsed promResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, errors.New("failed to decode prometheus response")
	}
	if parsed.Status != "success" {
		return nil, errors.New("prometheus query returned non-success status")
	}
	return parsed.Data.Result, nil
}

func firstSampleValue(samples []promSample) (float64, bool) {
	for _, s := range samples {
		if v, ok := s.floatVal(); ok {
			return v, true
		}
	}
	return 0, false
}

func meanSampleValue(samples []promSample, decimals int) *float64 {
	var sum float64
	count := 0
	for _, s := range samples {
		if v, ok := s.floatVal(); ok {
			sum += v
			count++
		}
	}
	if count == 0 {
		return nil
	}
	avg := roundTo(sum/float64(count), decimals)
	return &avg
}

func roundTo(v float64, decimals int) float64 {
	pow := math.Pow(10, float64(decimals))
	return math.Round(v*pow) / pow
}

func cloneSummary(s *Summary) *Summary {
	if s == nil {
		return nil
	}
	out := *s
	if s.Cluster != nil {
		c := *s.Cluster
		if s.Cluster.CPUUtilizationPercent != nil {
			v := *s.Cluster.CPUUtilizationPercent
			c.CPUUtilizationPercent = &v
		}
		if s.Cluster.MemoryUtilizationPercent != nil {
			v := *s.Cluster.MemoryUtilizationPercent
			c.MemoryUtilizationPercent = &v
		}
		if s.Cluster.NodeTemperaturesCelsius != nil {
			c.NodeTemperaturesCelsius = slices.Clone(s.Cluster.NodeTemperaturesCelsius)
		}
		out.Cluster = &c
	}
	if s.Storage != nil {
		st := *s.Storage
		if s.Storage.CapacityBytes != nil {
			v := *s.Storage.CapacityBytes
			st.CapacityBytes = &v
		}
		if s.Storage.UsedBytes != nil {
			v := *s.Storage.UsedBytes
			st.UsedBytes = &v
		}
		if s.Storage.UtilizationPercent != nil {
			v := *s.Storage.UtilizationPercent
			st.UtilizationPercent = &v
		}
		out.Storage = &st
	}
	if s.GitOps != nil {
		g := *s.GitOps
		out.GitOps = &g
	}
	if s.Database != nil {
		d := DatabaseSummary{
			Clusters: slices.Clone(s.Database.Clusters),
		}
		out.Database = &d
	}
	out.Alerts = AlertsSummary{
		FiringCount: s.Alerts.FiringCount,
		Alerts:      slices.Clone(s.Alerts.Alerts),
	}
	if out.Alerts.Alerts == nil {
		out.Alerts.Alerts = []Alert{}
	}
	if s.DegradedSections != nil {
		out.DegradedSections = slices.Clone(s.DegradedSections)
	}
	return &out
}
