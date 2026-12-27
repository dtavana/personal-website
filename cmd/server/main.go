package main

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	rootcontent "github.com/dtavana/personal-website/content"
	"github.com/dtavana/personal-website/internal/api"
	"github.com/dtavana/personal-website/internal/content"
	"github.com/dtavana/personal-website/internal/homelab"
	"github.com/dtavana/personal-website/internal/homeassistant"
	"github.com/dtavana/personal-website/internal/pihole"
	"github.com/dtavana/personal-website/internal/store"
	"github.com/dtavana/personal-website/web"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))
	slog.SetDefault(logger)

	port := envOr("PORT", "8080")
	internalPort := envOr("INTERNAL_PORT", "8081")
	internalToken := os.Getenv("INTERNAL_API_TOKEN")
	version := envOr("APP_VERSION", "dev")

	if internalToken == "" {
		logger.Warn("INTERNAL_API_TOKEN not set; internal API will reject all requests")
	}

	portfolio, err := content.Load(rootcontent.FS)
	if err != nil {
		logger.Error("failed to load embedded content", "error", err)
		os.Exit(1)
	}

	staticFS, err := fs.Sub(web.DistFS, "dist")
	if err != nil {
		logger.Error("failed to mount embedded web/dist", "error", err)
		os.Exit(1)
	}

	// Future CloudNativePG hook: inspect os.Getenv("DATABASE_URL") here and
	// return a pgx-backed store implementing store.Store.
	db := store.NewMemoryStore()
	defer db.Close()

	var homelabClient *homelab.Client
	if promURL := os.Getenv("PROMETHEUS_URL"); promURL != "" {
		cacheTTL := homelab.DefaultCacheTTL
		if rawTTL := os.Getenv("HOMELAB_CACHE_TTL"); rawTTL != "" {
			parsedTTL, parseErr := time.ParseDuration(rawTTL)
			if parseErr != nil || parsedTTL <= 0 {
				logger.Warn("invalid HOMELAB_CACHE_TTL; using default", "value", rawTTL, "default", cacheTTL.String())
			} else {
				cacheTTL = parsedTTL
			}
		}
		client, clientErr := homelab.NewClient(homelab.Config{
			BaseURL:  promURL,
			CacheTTL: cacheTTL,
			Logger:   logger,
		})
		if clientErr != nil {
			logger.Error("invalid PROMETHEUS_URL; /internal/api/v1/homelab/summary will return 503", "error", clientErr)
		} else {
			homelabClient = client
			logger.Info("homelab monitoring enabled", "cache_ttl", cacheTTL.String())
		}
	} else {
		logger.Info("PROMETHEUS_URL not set; /internal/api/v1/homelab/summary will return 503")
	}

	var piholeClient *pihole.Client
	if piholeURL := strings.TrimSpace(os.Getenv("PIHOLE_URL")); piholeURL != "" {
		cacheTTL := pihole.DefaultCacheTTL
		if raw := strings.TrimSpace(os.Getenv("PIHOLE_CACHE_TTL")); raw != "" {
			if parsed, err := time.ParseDuration(raw); err == nil && parsed > 0 {
				cacheTTL = parsed
			} else {
				logger.Warn("invalid PIHOLE_CACHE_TTL; using default", "default", cacheTTL.String())
			}
		}
		client, err := pihole.NewClient(pihole.Config{
			BaseURL:  piholeURL,
			Password: os.Getenv("PIHOLE_PASSWORD"),
			CacheTTL: cacheTTL,
		})
		if err != nil {
			logger.Error("invalid Pi-hole configuration; endpoint will return 503", "error", err)
		} else {
			piholeClient = client
			logger.Info("pi-hole client configured", "cache_ttl", cacheTTL.String())
		}
	}

	haClient := newHomeAssistantClient(logger)
	cfg := api.Config{
		Version:          version,
		InternalAPIToken: internalToken,
		Portfolio:        portfolio,
		Homelab:          homelabClient,
		Store:            db,
		Pihole:           piholeClient,
		HomeAssistant:    haClient,
		Logger:           logger,
		StaticFS:         staticFS,
	}

	publicSrv := &http.Server{
		Addr:              ":" + port,
		Handler:           api.NewPublicRouter(cfg),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	internalSrv := &http.Server{
		Addr:              ":" + internalPort,
		Handler:           api.NewInternalRouter(cfg),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 2)
	go func() {
		logger.Info("public server starting", "addr", publicSrv.Addr, "version", version)
		errCh <- publicSrv.ListenAndServe()
	}()
	go func() {
		logger.Info("internal server starting", "addr", internalSrv.Addr, "version", version)
		errCh <- internalSrv.ListenAndServe()
	}()

	sigCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server failed", "error", err)
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = publicSrv.Shutdown(shutdownCtx)
			_ = internalSrv.Shutdown(shutdownCtx)
			os.Exit(1)
		}
	case <-sigCtx.Done():
		logger.Info("shutdown signal received")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := publicSrv.Shutdown(shutdownCtx); err != nil {
			logger.Error("public graceful shutdown error", "error", err)
		}
		if err := internalSrv.Shutdown(shutdownCtx); err != nil {
			logger.Error("internal graceful shutdown error", "error", err)
		}
	}
}

func newHomeAssistantClient(logger *slog.Logger) *homeassistant.Client {
	haURL := os.Getenv("HOME_ASSISTANT_URL")
	haToken := os.Getenv("HOME_ASSISTANT_TOKEN")
	if haURL == "" && haToken == "" {
		return nil
	}
	if haURL == "" || haToken == "" {
		logger.Warn("home assistant partially configured; /internal/api/v1/home/summary will return 503",
			"url_set", haURL != "",
			"token_set", haToken != "",
		)
		return nil
	}

	entities := homeassistant.ParseEntityList(os.Getenv("HOME_ASSISTANT_ENTITIES"))

	lowBatteryThreshold := homeassistant.DefaultLowBatteryThreshold
	if raw := os.Getenv("HOME_ASSISTANT_LOW_BATTERY_THRESHOLD"); raw != "" {
		parsed, err := strconv.ParseFloat(raw, 64)
		if err != nil || parsed <= 0 || parsed > 100 {
			logger.Warn("invalid HOME_ASSISTANT_LOW_BATTERY_THRESHOLD; using default",
				"default", homeassistant.DefaultLowBatteryThreshold,
			)
		} else {
			lowBatteryThreshold = parsed
		}
	}

	cacheTTL := homeassistant.DefaultCacheTTL
	if raw := os.Getenv("HOME_ASSISTANT_CACHE_TTL"); raw != "" {
		parsed, err := time.ParseDuration(raw)
		if err != nil || parsed <= 0 {
			logger.Warn("invalid HOME_ASSISTANT_CACHE_TTL; using default",
				"default", homeassistant.DefaultCacheTTL.String(),
			)
		} else {
			cacheTTL = parsed
		}
	}

	client, err := homeassistant.NewClient(homeassistant.Config{
		BaseURL:             haURL,
		Token:               haToken,
		Entities:            entities,
		LowBatteryThreshold: lowBatteryThreshold,
		CacheTTL:            cacheTTL,
	})
	if err != nil {
		logger.Warn("failed to initialize home assistant client; /internal/api/v1/home/summary will return 503",
			"error", err,
		)
		return nil
	}

	logger.Info("home assistant client enabled",
		"entity_count", len(entities),
		"low_battery_threshold", lowBatteryThreshold,
		"cache_ttl", cacheTTL.String(),
	)
	return client
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
