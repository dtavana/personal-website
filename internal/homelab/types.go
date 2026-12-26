package homelab

import "time"

const (
	// StatusOK indicates healthy core cluster metrics and no active warnings or failures.
	StatusOK = "ok"
	// StatusDegraded indicates partial metric failures, non-critical alerts, or degraded resources.
	StatusDegraded = "degraded"
	// StatusError indicates critical alerts, faulted storage volumes, or no ready nodes.
	StatusError = "error"
)

// Summary is the typed, sanitized homelab and Kubernetes cluster health snapshot.
type Summary struct {
	Status           string           `json:"status" example:"ok" enum:"ok,degraded,error" doc:"Overall homelab health status"`
	Cluster          *ClusterSummary  `json:"cluster,omitempty" doc:"Kubernetes node readiness and resource utilization"`
	Storage          *StorageSummary  `json:"storage,omitempty" doc:"Longhorn volume health and storage capacity summary"`
	GitOps           *GitOpsSummary   `json:"gitops,omitempty" doc:"Flux Kustomization and HelmRelease reconciliation counts"`
	Database         *DatabaseSummary `json:"database,omitempty" doc:"CloudNativePG cluster status (omitted when CNPG metrics are absent)"`
	Alerts           AlertsSummary    `json:"alerts" doc:"Active firing Alertmanager alerts (excluding Watchdog)"`
	DegradedSections []string         `json:"degraded_sections,omitempty" doc:"Sections with unavailable or failed Prometheus queries"`
	FetchedAt        time.Time        `json:"fetched_at" example:"2026-12-25T19:00:00Z" doc:"Timestamp when this snapshot was collected from Prometheus"`
	Cached           bool             `json:"cached" example:"false" doc:"Whether this response was served from the in-memory TTL cache"`
}

// ClusterSummary aggregates node readiness, CPU/memory utilization, and optional temperatures.
type ClusterSummary struct {
	NodeCount                int               `json:"node_count" example:"3" doc:"Total number of Kubernetes nodes"`
	ReadyCount               int               `json:"ready_count" example:"3" doc:"Number of nodes reporting Ready=true"`
	CPUUtilizationPercent    *float64          `json:"cpu_utilization_percent,omitempty" example:"18.42" doc:"Mean node CPU utilization percentage (5m rate)"`
	MemoryUtilizationPercent *float64          `json:"memory_utilization_percent,omitempty" example:"46.15" doc:"Mean node memory utilization percentage"`
	NodeTemperaturesCelsius  []NodeTemperature `json:"node_temperatures_celsius,omitempty" doc:"Maximum hwmon temperature sensor reading per node in Celsius"`
}

// NodeTemperature reports a node's peak hardware sensor temperature.
type NodeTemperature struct {
	Node    string  `json:"node" example:"k3s-node-1" doc:"Node exporter instance label"`
	Celsius float64 `json:"celsius" example:"48.5" doc:"Maximum temperature sensor reading in Celsius"`
}

// StorageSummary aggregates Longhorn volume robustness and node storage capacity.
type StorageSummary struct {
	VolumeCount        int      `json:"volume_count" example:"12" doc:"Total number of Longhorn volumes"`
	HealthyVolumes     int      `json:"healthy_volumes" example:"12" doc:"Volumes in healthy robustness state"`
	DegradedVolumes    int      `json:"degraded_volumes" example:"0" doc:"Volumes in degraded robustness state"`
	FaultedVolumes     int      `json:"faulted_volumes" example:"0" doc:"Volumes in faulted robustness state"`
	UnknownVolumes     int      `json:"unknown_volumes" example:"0" doc:"Volumes in unknown robustness state"`
	CapacityBytes      *int64   `json:"capacity_bytes,omitempty" example:"1073741824000" doc:"Total Longhorn node storage capacity in bytes"`
	UsedBytes          *int64   `json:"used_bytes,omitempty" example:"214748364800" doc:"Total Longhorn node storage usage in bytes"`
	UtilizationPercent *float64 `json:"utilization_percent,omitempty" example:"20.0" doc:"Longhorn storage utilization percentage"`
}

// GitOpsSummary aggregates Flux reconciliation readiness counts.
type GitOpsSummary struct {
	Kustomizations ResourceHealthCount `json:"kustomizations" doc:"Flux Kustomization Ready condition counts"`
	HelmReleases   ResourceHealthCount `json:"helm_releases" doc:"Flux HelmRelease Ready condition counts"`
}

// ResourceHealthCount summarizes Ready/Failed/Unknown counts for a resource kind.
type ResourceHealthCount struct {
	Total   int `json:"total" example:"15" doc:"Total tracked resources"`
	Ready   int `json:"ready" example:"15" doc:"Resources with Ready=True"`
	Failed  int `json:"failed" example:"0" doc:"Resources with Ready=False"`
	Unknown int `json:"unknown" example:"0" doc:"Resources with Ready=Unknown"`
}

// DatabaseSummary aggregates CloudNativePG cluster availability.
type DatabaseSummary struct {
	Clusters []DatabaseCluster `json:"clusters" doc:"Observed CloudNativePG clusters"`
}

// DatabaseCluster represents one CloudNativePG cluster's collector readiness.
type DatabaseCluster struct {
	Name           string `json:"name" example:"homelab-postgres" doc:"CloudNativePG cluster name"`
	Namespace      string `json:"namespace" example:"postgres-system" doc:"Kubernetes namespace"`
	Ready          bool   `json:"ready" example:"true" doc:"True when all observed instances report cnpg_collector_up == 1"`
	Instances      int    `json:"instances" example:"1" doc:"Total observed PostgreSQL instances"`
	ReadyInstances int    `json:"ready_instances" example:"1" doc:"Instances reporting cnpg_collector_up == 1"`
}

// AlertsSummary summarizes active firing Alertmanager alerts.
type AlertsSummary struct {
	FiringCount int     `json:"firing_count" example:"0" doc:"Total deduplicated firing alerts (excluding Watchdog)"`
	Alerts      []Alert `json:"alerts" doc:"Active firing alerts ordered by severity"`
}

// Alert is a sanitized view of a firing Prometheus/Alertmanager alert.
type Alert struct {
	AlertName string `json:"alertname" example:"NodeMemoryHigh" doc:"Alert rule name"`
	Severity  string `json:"severity,omitempty" example:"warning" doc:"Alert severity label"`
	Namespace string `json:"namespace,omitempty" example:"monitoring-system" doc:"Kubernetes namespace label, if present"`
}
