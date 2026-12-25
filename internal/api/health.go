package api

import (
	"context"
	"math"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

type HealthOutput struct {
	Body struct {
		Status        string  `json:"status" example:"ok" doc:"Overall service health"`
		Version       string  `json:"version" example:"dev" doc:"Build version"`
		UptimeSeconds float64 `json:"uptime_seconds" example:"12.34" doc:"Seconds since server start"`
		Database      string  `json:"database" example:"ok" doc:"Backing store connectivity status"`
	}
}

func (s *Server) registerHealthRoutes(api huma.API, prefix string) {
	huma.Get(api, prefix+"/health", func(ctx context.Context, _ *struct{}) (*HealthOutput, error) {
		dbStatus := "ok"
		if s.store != nil {
			if err := s.store.Ping(ctx); err != nil {
				dbStatus = "degraded"
			}
		}

		out := &HealthOutput{}
		out.Body.Status = "ok"
		out.Body.Version = s.version
		out.Body.UptimeSeconds = math.Round(time.Since(s.startedAt).Seconds()*100) / 100
		out.Body.Database = dbStatus
		return out, nil
	})
}
