package api

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/dtavana/personal-website/internal/pihole"
)

type PiholeSummary pihole.Summary

type PiholeSummaryOutput struct {
	Body PiholeSummary
}

func (s *Server) registerPiholeRoutes(api huma.API, prefix string) {
	huma.Register(api, huma.Operation{
		OperationID: "get-pihole-summary",
		Method:      http.MethodGet,
		Path:        prefix + "/pihole/summary",
		Summary:     "Get Pi-hole DNS and ad-blocking summary",
		Description: "Returns cached DNS query statistics, blocking status, active client count, blocklist size, and top blocked domains from Pi-hole v6.",
		Tags:        []string{"Pi-hole"},
		Errors: []int{
			http.StatusUnauthorized,
			http.StatusBadGateway,
			http.StatusServiceUnavailable,
		},
	}, func(ctx context.Context, _ *struct{}) (*PiholeSummaryOutput, error) {
		if s.pihole == nil {
			return nil, huma.Error503ServiceUnavailable("pi-hole integration is not configured")
		}

		summary, err := s.pihole.Summary(ctx)
		if err != nil {
			s.logger.Error("failed to fetch pi-hole summary", "error", err)
			return nil, huma.Error502BadGateway("failed to fetch pi-hole summary")
		}

		return &PiholeSummaryOutput{Body: PiholeSummary(summary)}, nil
	})
}
