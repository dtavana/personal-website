package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/dtavana/personal-website/internal/homeassistant"
)

// HomeSummary gives the Home Assistant summary a unique OpenAPI schema name in Huma.
type HomeSummary homeassistant.Summary

// HomeSummaryOutput wraps the curated read-only Home Assistant snapshot.
type HomeSummaryOutput struct {
	Body HomeSummary
}

func (s *Server) registerHomeRoutes(api huma.API, prefix string) {
	huma.Register(api, huma.Operation{
		OperationID: "get-home-summary",
		Method:      http.MethodGet,
		Path:        prefix + "/home/summary",
		Summary:     "Get Home Assistant summary",
		Description: "Returns a curated, strictly read-only snapshot of allowlisted Home Assistant entities and low-battery sensor alerts.",
		Tags:        []string{"Home Assistant"},
		Errors:      []int{http.StatusUnauthorized, http.StatusBadGateway, http.StatusServiceUnavailable},
	}, func(ctx context.Context, _ *struct{}) (*HomeSummaryOutput, error) {
		if s.homeAssistant == nil {
			return nil, huma.Error503ServiceUnavailable("home assistant integration is not configured")
		}

		summary, err := s.homeAssistant.GetSummary(ctx)
		if err != nil {
			switch {
			case errors.Is(err, homeassistant.ErrNotConfigured):
				return nil, huma.Error503ServiceUnavailable("home assistant integration is not configured")
			case errors.Is(err, homeassistant.ErrUnauthorized):
				s.logger.Warn("home assistant rejected credentials")
				return nil, huma.Error502BadGateway("home assistant rejected credentials")
			default:
				s.logger.Error("home assistant summary fetch failed", "error", err)
				return nil, huma.Error502BadGateway("failed to fetch home assistant state")
			}
		}

		return &HomeSummaryOutput{Body: HomeSummary(summary)}, nil
	})
}
