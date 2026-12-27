package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/dtavana/personal-website/internal/homelab"
)

// HomelabSummaryOutput wraps the Prometheus-backed homelab health summary response.
type HomelabSummaryOutput struct {
	Body homelab.Summary
}

func (s *Server) registerHomelabRoutes(api huma.API, prefix string) {
	huma.Register(api, huma.Operation{
		OperationID: "get-homelab-summary",
		Method:      http.MethodGet,
		Path:        prefix + "/homelab/summary",
		Summary:     "Get homelab & cluster health summary",
		Description: "Returns a cached, sanitized summary of Kubernetes nodes, Longhorn storage, Flux GitOps reconciliation, CloudNativePG clusters, and active Alertmanager alerts (excluding Watchdog) sourced from Prometheus.",
		Tags:        []string{"Homelab"},
		Errors:      []int{http.StatusServiceUnavailable, http.StatusBadGateway},
	}, func(ctx context.Context, _ *struct{}) (*HomelabSummaryOutput, error) {
		if s.homelab == nil {
			return nil, huma.Error503ServiceUnavailable("homelab monitoring is not configured")
		}

		summary, err := s.homelab.Summary(ctx)
		if err != nil {
			s.logger.Warn("homelab_summary_failed", "error", err)
			return nil, huma.Error502BadGateway("failed to query prometheus")
		}

		return &HomelabSummaryOutput{Body: *summary}, nil
	})
}
